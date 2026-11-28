package vault

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	cfg "github.com/Zik42/data-manager/internal/config"
)

type Kind string

const (
	KindFile Kind = "file"
	KindDir  Kind = "dir"
)

// Entry is the in-memory view of a blob. Name, Kind, Ext, Size, FileCount,
// Mode and CreatedAt are derived from the wrapper directory; only tags, note
// and imported_at are persisted in the sidecar.
type Entry struct {
	Version    int       `json:"version"`
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Kind       Kind      `json:"kind"`
	Ext        string    `json:"ext,omitempty"`
	MIME       string    `json:"mime,omitempty"`
	Size       int64     `json:"size"`
	FileCount  int       `json:"file_count,omitempty"`
	Mode       uint32    `json:"mode,omitempty"`
	CreatedAt  time.Time `json:"created_at,omitempty"`
	ImportedAt time.Time `json:"imported_at,omitempty"`
	Tags       []string  `json:"tags,omitempty"`
	Note       string    `json:"note,omitempty"`
}

type sidecarEntry struct {
	Version    int       `json:"version"`
	ID         string    `json:"id"`
	ImportedAt time.Time `json:"imported_at,omitempty"`
	Tags       []string  `json:"tags,omitempty"`
	Note       string    `json:"note,omitempty"`
}

func NewID() (string, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return "", err
	}
	return id.String(), nil
}

func (e *Entry) Validate() error {
	if e.Version == 0 {
		e.Version = FormatVersion
	}
	if e.Version != FormatVersion {
		return fmt.Errorf("unsupported entry version %d", e.Version)
	}
	if _, err := uuid.Parse(e.ID); err != nil {
		return fmt.Errorf("invalid id %q: %w", e.ID, err)
	}
	if e.Kind != KindFile && e.Kind != KindDir {
		return fmt.Errorf("invalid kind %q", e.Kind)
	}
	if _, err := SanitizeName(e.Name); err != nil {
		return err
	}
	if e.Size < 0 || e.FileCount < 0 {
		return errors.New("negative size or file count")
	}
	if e.Mode > 0o7777 {
		return fmt.Errorf("invalid mode %o", e.Mode)
	}
	return nil
}

// RootChild returns the single top-level entry inside a blob wrapper.
func RootChild(wrapper string) (string, os.FileInfo, error) {
	items, err := os.ReadDir(wrapper)
	if err != nil {
		return "", nil, err
	}
	if len(items) != 1 {
		return "", nil, fmt.Errorf("%s must contain exactly one entry, found %d", wrapper, len(items))
	}
	name := items[0].Name()
	info, err := os.Lstat(filepath.Join(wrapper, name))
	if err != nil {
		return "", nil, err
	}
	return name, info, nil
}

func loadEntryAt(id, wrapper, sidecar string) (*Entry, error) {
	var sc sidecarEntry
	if b, err := os.ReadFile(sidecar); err == nil {
		if err := json.Unmarshal(b, &sc); err != nil {
			return nil, fmt.Errorf("parse entry %s: %w", id, err)
		}
		if sc.Version != 0 && sc.Version != FormatVersion {
			return nil, fmt.Errorf("entry %s uses unsupported version %d", id, sc.Version)
		}
		if sc.ID != "" && sc.ID != id {
			return nil, fmt.Errorf("entry filename %s does not match id %s", id, sc.ID)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	name, info, err := RootChild(wrapper)
	if err != nil {
		return nil, err
	}
	e := &Entry{
		Version:    FormatVersion,
		ID:         id,
		Name:       name,
		ImportedAt: sc.ImportedAt,
		Tags:       NormalizeTags(sc.Tags),
		Note:       strings.TrimSpace(sc.Note),
		CreatedAt:  info.ModTime(),
		Mode:       uint32(info.Mode().Perm()),
	}
	switch {
	case info.Mode().IsRegular():
		e.Kind = KindFile
		e.Size = info.Size()
		e.Ext = filepath.Ext(name)
	case info.IsDir():
		e.Kind = KindDir
		size, files, err := DirStats(filepath.Join(wrapper, name))
		if err != nil {
			return nil, err
		}
		e.Size = size
		e.FileCount = files
	default:
		return nil, fmt.Errorf("blob %s root entry is not a regular file or directory", id)
	}
	if e.ImportedAt.IsZero() {
		if wrapperInfo, err := os.Stat(wrapper); err == nil {
			e.ImportedAt = wrapperInfo.ModTime()
		}
	}
	return e, nil
}

func (v *Vault) LoadEntry(id string) (*Entry, error) {
	return loadEntryAt(id, v.BlobPath(id), v.EntryPath(id))
}

func (v *Vault) SaveEntry(e *Entry) error {
	if err := e.Validate(); err != nil {
		return err
	}
	sc := sidecarEntry{
		Version:    FormatVersion,
		ID:         e.ID,
		ImportedAt: e.ImportedAt,
		Tags:       NormalizeTags(e.Tags),
		Note:       strings.TrimSpace(e.Note),
	}
	b, err := json.MarshalIndent(sc, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return cfg.WriteFileAtomic(v.EntryPath(e.ID), b, 0o600)
}

func (v *Vault) DeleteEntry(id string) error {
	err := os.Remove(v.EntryPath(id))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// ScanEntries scans wrapper directories, so blobs without sidecars are still
// visible. Malformed wrappers are reported separately.
func (v *Vault) ScanEntries() ([]*Entry, []error) {
	items, err := os.ReadDir(v.Path)
	if err != nil {
		return nil, []error{err}
	}
	var entries []*Entry
	var errs []error
	for _, item := range items {
		if item.Name() == MetaDir {
			continue
		}
		if !item.IsDir() {
			errs = append(errs, fmt.Errorf("%s is not a blob wrapper directory; run `data migrate` if this is a v1 vault", filepath.Join(v.Path, item.Name())))
			continue
		}
		if _, err := uuid.Parse(item.Name()); err != nil {
			errs = append(errs, fmt.Errorf("unknown entry at vault root: %s", item.Name()))
			continue
		}
		e, err := v.LoadEntry(item.Name())
		if err != nil {
			errs = append(errs, err)
			continue
		}
		entries = append(entries, e)
	}
	return entries, errs
}

func (v *Vault) EntryIDs() ([]string, error) {
	items, err := os.ReadDir(v.Path)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, item := range items {
		if item.Name() == MetaDir || !item.IsDir() {
			continue
		}
		if _, err := uuid.Parse(item.Name()); err == nil {
			ids = append(ids, item.Name())
		}
	}
	return ids, nil
}

type Location struct {
	Vault *Vault
	Entry *Entry
}

// Resolve finds an entry by full id or unique prefix across vaults.
func Resolve(vaults []*Vault, prefix string) ([]Location, error) {
	prefix = strings.ToLower(strings.TrimSpace(prefix))
	if prefix == "" {
		return nil, errors.New("empty blob id")
	}
	matches := make(map[string][]Location)
	for _, v := range vaults {
		entries, _ := v.ScanEntries()
		for _, e := range entries {
			if e.ID == prefix || strings.HasPrefix(e.ID, prefix) {
				matches[e.ID] = append(matches[e.ID], Location{Vault: v, Entry: e})
			}
		}
	}
	switch len(matches) {
	case 0:
		return nil, fmt.Errorf("blob %q not found", prefix)
	case 1:
		for _, locs := range matches {
			return locs, nil
		}
	}
	var ids []string
	for id, locs := range matches {
		name := id
		if len(locs) > 0 {
			name = fmt.Sprintf("%s (%s)", id, locs[0].Entry.Name)
		}
		ids = append(ids, name)
	}
	sortStrings(ids)
	return nil, fmt.Errorf("prefix %q is ambiguous: %s", prefix, strings.Join(ids, ", "))
}

func sortStrings(values []string) {
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && values[j] < values[j-1]; j-- {
			values[j], values[j-1] = values[j-1], values[j]
		}
	}
}

func NormalizeTags(tags []string) []string {
	seen := make(map[string]struct{}, len(tags))
	out := make([]string, 0, len(tags))
	for _, tag := range tags {
		tag = strings.TrimSpace(tag)
		if tag == "" {
			continue
		}
		if _, ok := seen[tag]; ok {
			continue
		}
		seen[tag] = struct{}{}
		out = append(out, tag)
	}
	return out
}

func AddTags(e *Entry, tags []string) bool {
	before := len(e.Tags)
	e.Tags = NormalizeTags(append(e.Tags, tags...))
	return len(e.Tags) != before
}

func RemoveTags(e *Entry, tags []string) bool {
	remove := make(map[string]struct{}, len(tags))
	for _, tag := range tags {
		remove[tag] = struct{}{}
	}
	before := len(e.Tags)
	out := e.Tags[:0]
	for _, tag := range e.Tags {
		if _, ok := remove[tag]; !ok {
			out = append(out, tag)
		}
	}
	e.Tags = out
	return len(e.Tags) != before
}

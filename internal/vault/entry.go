package vault

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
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

type Entry struct {
	Version    int       `json:"version"`
	ID         string    `json:"id"`
	Kind       Kind      `json:"kind"`
	Name       string    `json:"name"`
	Ext        string    `json:"ext,omitempty"`
	MIME       string    `json:"mime,omitempty"`
	Size       int64     `json:"size"`
	SHA256     string    `json:"sha256,omitempty"`
	TreeSHA256 string    `json:"tree_sha256,omitempty"`
	FileCount  int       `json:"file_count,omitempty"`
	Mode       uint32    `json:"mode,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	ImportedAt time.Time `json:"imported_at"`
	Tags       []string  `json:"tags,omitempty"`
	Note       string    `json:"note,omitempty"`
}

const (
	TreeKindFile    = "file"
	TreeKindDir     = "dir"
	TreeKindSymlink = "symlink"
)

type TreeEntry struct {
	Path   string    `json:"path"`
	Kind   string    `json:"kind"`
	Size   int64     `json:"size,omitempty"`
	Mode   uint32    `json:"mode,omitempty"`
	SHA256 string    `json:"sha256,omitempty"`
	Target string    `json:"target,omitempty"`
	MTime  time.Time `json:"mtime,omitempty"`
}

type Tree struct {
	Version   int         `json:"version"`
	RootMode  uint32      `json:"root_mode"`
	RootMTime time.Time   `json:"root_mtime,omitempty"`
	Entries   []TreeEntry `json:"entries"`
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
	if e.Kind == KindFile {
		if !isHexHash(e.SHA256) {
			return errors.New("file entry has invalid sha256")
		}
	} else {
		if !isHexHash(e.TreeSHA256) {
			return errors.New("directory entry has invalid tree sha256")
		}
	}
	return nil
}

func (t *Tree) Normalize() {
	if t.Version == 0 {
		t.Version = FormatVersion
	}
	for i := range t.Entries {
		t.Entries[i].Path = filepath.ToSlash(filepath.Clean(t.Entries[i].Path))
	}
	sort.Slice(t.Entries, func(i, j int) bool { return t.Entries[i].Path < t.Entries[j].Path })
}

func (t *Tree) Validate() error {
	if t.Version == 0 {
		t.Version = FormatVersion
	}
	if t.Version != FormatVersion {
		return fmt.Errorf("unsupported tree version %d", t.Version)
	}
	if t.RootMode > 0o7777 {
		return fmt.Errorf("invalid root mode %o", t.RootMode)
	}
	seen := make(map[string]struct{}, len(t.Entries))
	for _, e := range t.Entries {
		p := filepath.ToSlash(e.Path)
		if p == "" || p == "." || strings.HasPrefix(p, "/") || p == ".." || strings.HasPrefix(p, "../") || strings.Contains(p, "/../") {
			return fmt.Errorf("unsafe tree path %q", e.Path)
		}
		if _, ok := seen[p]; ok {
			return fmt.Errorf("duplicate tree path %q", p)
		}
		seen[p] = struct{}{}
		if e.Mode > 0o7777 {
			return fmt.Errorf("invalid mode for %s", p)
		}
		switch e.Kind {
		case TreeKindFile:
			if !isHexHash(e.SHA256) {
				return fmt.Errorf("invalid sha256 for %s", p)
			}
		case TreeKindDir:
		case TreeKindSymlink:
			if e.Target == "" {
				return fmt.Errorf("empty symlink target for %s", p)
			}
		default:
			return fmt.Errorf("invalid kind %q for %s", e.Kind, p)
		}
	}
	return nil
}

// Hash is a canonical digest of the tree: paths, kinds, modes, sizes, content
// hashes and symlink targets. Mtimes are deliberately excluded.
func (t *Tree) Hash() string {
	copyEntries := append([]TreeEntry(nil), t.Entries...)
	sort.Slice(copyEntries, func(i, j int) bool { return copyEntries[i].Path < copyEntries[j].Path })
	h := sha256.New()
	fmt.Fprintf(h, "data-tree-v1\x00%o\x00", t.RootMode)
	for _, e := range copyEntries {
		fmt.Fprintf(h, "%s\x00%s\x00%o\x00%d\x00%s\x00%s\n",
			filepath.ToSlash(e.Path), e.Kind, e.Mode, e.Size, e.SHA256, e.Target)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (t *Tree) TotalSize() int64 {
	var total int64
	for _, e := range t.Entries {
		if e.Kind == TreeKindFile {
			total += e.Size
		}
	}
	return total
}

func (t *Tree) FileCount() int {
	var n int
	for _, e := range t.Entries {
		if e.Kind == TreeKindFile {
			n++
		}
	}
	return n
}

func (v *Vault) LoadEntry(id string) (*Entry, error) {
	b, err := os.ReadFile(v.EntryPath(id))
	if err != nil {
		return nil, err
	}
	var e Entry
	if err := json.Unmarshal(b, &e); err != nil {
		return nil, fmt.Errorf("parse entry %s: %w", id, err)
	}
	if e.ID != id {
		return nil, fmt.Errorf("entry filename %s does not match id %s", id, e.ID)
	}
	if err := e.Validate(); err != nil {
		return nil, fmt.Errorf("entry %s: %w", id, err)
	}
	return &e, nil
}

func (v *Vault) SaveEntry(e *Entry) error {
	if err := e.Validate(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(e, "", "  ")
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

func (v *Vault) LoadTree(id string) (*Tree, error) {
	b, err := os.ReadFile(v.TreePath(id))
	if err != nil {
		return nil, err
	}
	var t Tree
	if err := json.Unmarshal(b, &t); err != nil {
		return nil, fmt.Errorf("parse tree %s: %w", id, err)
	}
	t.Normalize()
	if err := t.Validate(); err != nil {
		return nil, fmt.Errorf("tree %s: %w", id, err)
	}
	return &t, nil
}

func (v *Vault) SaveTree(id string, t *Tree) error {
	t.Normalize()
	if err := t.Validate(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return cfg.WriteFileAtomic(v.TreePath(id), b, 0o600)
}

func (v *Vault) DeleteTree(id string) error {
	err := os.Remove(v.TreePath(id))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// ScanEntries loads every entry sidecar. Parse errors are returned separately
// so read-only commands can still show the healthy part of the vault.
func (v *Vault) ScanEntries() ([]*Entry, []error) {
	dir := filepath.Join(v.Meta, "entries")
	items, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, []error{fmt.Errorf("%s: entries directory is missing", v.Path)}
		}
		return nil, []error{err}
	}
	var entries []*Entry
	var errs []error
	for _, item := range items {
		if item.IsDir() || !strings.HasSuffix(item.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(item.Name(), ".json")
		e, err := v.LoadEntry(id)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		entries = append(entries, e)
	}
	return entries, errs
}

func (v *Vault) EntryIDs() ([]string, error) {
	items, err := os.ReadDir(filepath.Join(v.Meta, "entries"))
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(items))
	for _, item := range items {
		if !item.IsDir() && strings.HasSuffix(item.Name(), ".json") {
			ids = append(ids, strings.TrimSuffix(item.Name(), ".json"))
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
	sort.Strings(ids)
	return nil, fmt.Errorf("prefix %q is ambiguous: %s", prefix, strings.Join(ids, ", "))
}

// FindByHash returns all entries with the given content hash.
func FindByHash(vaults []*Vault, kind Kind, hash string) []Location {
	var out []Location
	for _, v := range vaults {
		entries, _ := v.ScanEntries()
		for _, e := range entries {
			if e.Kind != kind {
				continue
			}
			if kind == KindFile && e.SHA256 == hash {
				out = append(out, Location{Vault: v, Entry: e})
			}
			if kind == KindDir && e.TreeSHA256 == hash {
				out = append(out, Location{Vault: v, Entry: e})
			}
		}
	}
	return out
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

func isHexHash(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

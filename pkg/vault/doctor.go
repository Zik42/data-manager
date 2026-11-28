package vault

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	SeverityError = "error"
	SeverityWarn  = "warn"
	SeverityInfo  = "info"
)

type Issue struct {
	Severity string `json:"severity"`
	Code     string `json:"code"`
	Vault    string `json:"vault,omitempty"`
	ID       string `json:"id,omitempty"`
	Path     string `json:"path,omitempty"`
	Message  string `json:"message"`
}

type InodeInfo struct {
	Vault   string  `json:"vault"`
	Path    string  `json:"path"`
	Total   uint64  `json:"total"`
	Free    uint64  `json:"free"`
	UsedPct float64 `json:"used_pct"`
}

type DoctorOptions struct {
	Fix bool
}

type DoctorResult struct {
	Issues []Issue     `json:"issues"`
	Inodes []InodeInfo `json:"inodes"`
	Fixed  int         `json:"fixed"`
	Vaults int         `json:"vaults"`
	Errors int         `json:"errors"`
	Warns  int         `json:"warnings"`
}

type doctorState struct {
	v          *Vault
	entryIDs   map[string]bool
	issues     []Issue
	fixed      int
	quarantine string
}

func (s *doctorState) add(severity, code, id, path, format string, args ...any) {
	s.issues = append(s.issues, Issue{
		Severity: severity,
		Code:     code,
		Vault:    s.v.Path,
		ID:       id,
		Path:     path,
		Message:  fmt.Sprintf(format, args...),
	})
}

func Doctor(vaults []*Vault, opts DoctorOptions) (*DoctorResult, error) {
	var unlocks []func()
	if opts.Fix {
		sorted := append([]*Vault(nil), vaults...)
		sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
		for _, v := range sorted {
			lock, err := v.Lock()
			if err != nil {
				return nil, err
			}
			unlocks = append(unlocks, func() { v.Unlock(lock) })
		}
	}
	defer func() {
		for i := len(unlocks) - 1; i >= 0; i-- {
			unlocks[i]()
		}
	}()

	result := &DoctorResult{
		Vaults: len(vaults),
		Issues: []Issue{},
		Inodes: []InodeInfo{},
	}
	vaultIDs := make(map[string][]string)
	for _, v := range vaults {
		vaultIDs[v.Config.ID] = append(vaultIDs[v.Config.ID], v.Path)
		state := &doctorState{
			v:        v,
			entryIDs: make(map[string]bool),
		}
		if total, free, err := inodeStats(v.Path); err == nil {
			used := 0.0
			if total > 0 {
				used = 100 * float64(total-free) / float64(total)
			}
			result.Inodes = append(result.Inodes, InodeInfo{
				Vault: v.Path, Path: v.Path, Total: total, Free: free, UsedPct: used,
			})
			switch {
			case total == 0:
				// Filesystems such as XFS report no fixed inode limit.
			case free == 0:
				state.add(SeverityError, "inodes_exhausted", "", v.Path, "no free inodes on the vault filesystem")
			case free < 1000:
				state.add(SeverityError, "inodes_low", "", v.Path, "only %d free inodes on the vault filesystem", free)
			case free*20 < total:
				state.add(SeverityWarn, "inodes_low", "", v.Path, "inode usage is %.1f%% (%d free)", used, free)
			}
		}
		state.scan(opts)
		result.Issues = append(result.Issues, state.issues...)
		result.Fixed += state.fixed
	}
	for id, paths := range vaultIDs {
		if len(paths) > 1 {
			result.Issues = append(result.Issues, Issue{
				Severity: SeverityWarn, Code: "duplicate_vault_id",
				Message: fmt.Sprintf("vault id %s is used by %s", id, strings.Join(paths, ", ")),
			})
		}
	}
	sort.Slice(result.Issues, func(i, j int) bool {
		rank := func(s string) int {
			switch s {
			case SeverityError:
				return 0
			case SeverityWarn:
				return 1
			default:
				return 2
			}
		}
		if rank(result.Issues[i].Severity) != rank(result.Issues[j].Severity) {
			return rank(result.Issues[i].Severity) < rank(result.Issues[j].Severity)
		}
		if result.Issues[i].Vault != result.Issues[j].Vault {
			return result.Issues[i].Vault < result.Issues[j].Vault
		}
		if result.Issues[i].ID != result.Issues[j].ID {
			return result.Issues[i].ID < result.Issues[j].ID
		}
		return result.Issues[i].Code < result.Issues[j].Code
	})
	for _, issue := range result.Issues {
		switch issue.Severity {
		case SeverityError:
			result.Errors++
		case SeverityWarn:
			result.Warns++
		}
	}
	return result, nil
}

func (s *doctorState) scan(opts DoctorOptions) {
	v := s.v
	rootItems, err := os.ReadDir(v.Path)
	if err != nil {
		s.add(SeverityError, "vault_root", "", v.Path, "cannot read vault root: %v", err)
		return
	}
	for _, item := range rootItems {
		name := item.Name()
		if name == MetaDir {
			continue
		}
		path := filepath.Join(v.Path, name)
		if !item.IsDir() {
			if _, err := uuid.Parse(name); err == nil {
				s.add(SeverityError, "legacy_blob", name, path, "blob is not a wrapper directory; run `data migrate`")
			} else {
				s.add(SeverityWarn, "unknown_root_entry", "", name, "unmanaged file at vault root")
			}
			continue
		}
		if _, err := uuid.Parse(name); err != nil {
			s.add(SeverityWarn, "unknown_root_entry", "", name, "unmanaged directory at vault root")
			continue
		}
		s.entryIDs[name] = true
		child, info, err := RootChild(path)
		if err != nil {
			s.add(SeverityError, "wrapper", name, path, "%v", err)
			continue
		}
		childPath := filepath.Join(path, child)
		switch {
		case info.Mode().IsRegular(), info.IsDir():
		default:
			s.add(SeverityError, "wrapper_root", name, childPath, "wrapper root must be a regular file or directory")
		}
		if _, err := v.LoadEntry(name); err != nil {
			s.add(SeverityError, "entry", name, path, "%v", err)
		}
	}

	entriesDir := filepath.Join(v.Meta, "entries")
	if items, err := os.ReadDir(entriesDir); err == nil {
		for _, item := range items {
			if item.IsDir() || !strings.HasSuffix(item.Name(), ".json") {
				if !item.IsDir() {
					s.add(SeverityWarn, "unknown_entry_file", "", item.Name(), "unexpected file in entries directory")
				}
				continue
			}
			id := strings.TrimSuffix(item.Name(), ".json")
			if !s.entryIDs[id] {
				path := filepath.Join(entriesDir, item.Name())
				s.add(SeverityError, "orphan_entry", id, path, "entry has no blob wrapper")
				if opts.Fix {
					s.quarantineEntry(id, path)
				}
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		s.add(SeverityError, "entries_dir", "", entriesDir, "cannot read entries: %v", err)
	}

	treesDir := filepath.Join(v.Meta, "trees")
	if items, err := os.ReadDir(treesDir); err == nil && len(items) > 0 {
		s.add(SeverityWarn, "legacy_trees", "", treesDir, "v1 tree manifests are no longer used")
		if opts.Fix {
			s.quarantinePath(treesDir, "trees")
		}
	}

	trashDir := filepath.Join(v.Meta, "trash")
	if items, err := os.ReadDir(trashDir); err == nil {
		for _, item := range items {
			if !item.IsDir() {
				continue
			}
			id := item.Name()
			blob := filepath.Join(trashDir, id, "blob")
			if _, _, err := RootChild(blob); err != nil {
				s.add(SeverityError, "trash_wrapper", id, blob, "invalid trash wrapper: %v", err)
			}
			if _, err := loadEntryAt(id, blob, filepath.Join(trashDir, id, "entry.json")); err != nil {
				s.add(SeverityError, "trash_entry", id, blob, "invalid trash entry: %v", err)
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		s.add(SeverityError, "trash_dir", "", trashDir, "cannot read trash: %v", err)
	}

	tmpDir := v.TmpDir()
	if items, err := os.ReadDir(tmpDir); err == nil {
		for _, item := range items {
			info, err := item.Info()
			if err != nil {
				continue
			}
			if time.Since(info.ModTime()) > 24*time.Hour {
				path := filepath.Join(tmpDir, item.Name())
				s.add(SeverityWarn, "stale_tmp", "", path, "stale temporary file")
				if opts.Fix {
					if err := os.RemoveAll(path); err == nil {
						s.fixed++
					}
				}
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		s.add(SeverityError, "tmp_dir", "", tmpDir, "cannot read tmp directory: %v", err)
	}
}

func (s *doctorState) ensureQuarantine() string {
	if s.quarantine != "" {
		return s.quarantine
	}
	base := filepath.Join(s.v.Meta, "quarantine", time.Now().UTC().Format("20060102-150405"))
	for i := 0; ; i++ {
		dir := base
		if i > 0 {
			dir = fmt.Sprintf("%s-%d", base, i)
		}
		if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
			if err := os.MkdirAll(dir, 0o700); err == nil {
				s.quarantine = dir
				return dir
			}
		}
		if i > 100 {
			return base
		}
	}
}

func (s *doctorState) quarantineEntry(id, path string) {
	dir := s.ensureQuarantine()
	dst := filepath.Join(dir, "entries", id+".json")
	_ = os.MkdirAll(filepath.Dir(dst), 0o700)
	if err := os.Rename(path, dst); err == nil {
		s.fixed++
	}
}

func (s *doctorState) quarantinePath(path, bucket string) {
	dir := s.ensureQuarantine()
	dst := filepath.Join(dir, bucket, filepath.Base(path))
	_ = os.MkdirAll(filepath.Dir(dst), 0o700)
	if err := os.Rename(path, dst); err == nil {
		s.fixed++
	}
}

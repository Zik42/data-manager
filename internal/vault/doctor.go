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

type DoctorOptions struct {
	Deep bool
	Fix  bool
}

type DoctorResult struct {
	Issues []Issue `json:"issues"`
	Fixed  int     `json:"fixed"`
	Vaults int     `json:"vaults"`
	Errors int     `json:"errors"`
	Warns  int     `json:"warnings"`
}

type doctorState struct {
	v          *Vault
	entryIDs   map[string]bool
	valid      map[string]*Entry
	treesMoved map[string]bool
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
	var locks []func()
	if opts.Fix {
		sorted := append([]*Vault(nil), vaults...)
		sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
		for _, v := range sorted {
			lock, err := v.Lock()
			if err != nil {
				return nil, err
			}
			locks = append(locks, func() { v.Unlock(lock) })
		}
	}
	defer func() {
		for i := len(locks) - 1; i >= 0; i-- {
			locks[i]()
		}
	}()

	result := &DoctorResult{Vaults: len(vaults), Issues: []Issue{}}
	byID := make(map[string][]Location)
	vaultIDs := make(map[string][]string)

	for _, v := range vaults {
		state := &doctorState{
			v:          v,
			entryIDs:   make(map[string]bool),
			valid:      make(map[string]*Entry),
			treesMoved: make(map[string]bool),
		}
		if v.Config.Version != FormatVersion {
			state.add(SeverityError, "vault_version", "", v.Meta, "unsupported vault format %d", v.Config.Version)
		}
		vaultIDs[v.Config.ID] = append(vaultIDs[v.Config.ID], v.Path)
		state.scan(opts)
		result.Issues = append(result.Issues, state.issues...)
		result.Fixed += state.fixed
		for id, e := range state.valid {
			byID[id] = append(byID[id], Location{Vault: v, Entry: e})
		}
	}

	// Cross-vault identity conflicts.
	for id, locs := range byID {
		if len(locs) < 2 {
			continue
		}
		first := locs[0]
		for _, loc := range locs[1:] {
			if first.Entry.Kind != loc.Entry.Kind {
				result.Issues = append(result.Issues, Issue{
					Severity: SeverityError, Code: "cross_vault_conflict", ID: id,
					Vault:   first.Vault.Path,
					Message: fmt.Sprintf("same id has different kinds in %s and %s", first.Vault.Path, loc.Vault.Path),
				})
				continue
			}
			h1, h2 := entryHash(first.Entry), entryHash(loc.Entry)
			if h1 != h2 {
				result.Issues = append(result.Issues, Issue{
					Severity: SeverityError, Code: "cross_vault_conflict", ID: id,
					Vault:   first.Vault.Path,
					Message: fmt.Sprintf("same id has different content in %s and %s", first.Vault.Path, loc.Vault.Path),
				})
			}
		}
	}

	// Duplicate content under different ids.
	type contentKey struct {
		kind Kind
		hash string
	}
	groups := make(map[contentKey][]string)
	for id, locs := range byID {
		if len(locs) == 0 {
			continue
		}
		e := locs[0].Entry
		groups[contentKey{e.Kind, entryHash(e)}] = append(groups[contentKey{e.Kind, entryHash(e)}], id)
	}
	for key, ids := range groups {
		if len(ids) < 2 {
			continue
		}
		sort.Strings(ids)
		shown := ids
		if len(shown) > 6 {
			shown = shown[:6]
		}
		result.Issues = append(result.Issues, Issue{
			Severity: SeverityInfo, Code: "duplicate_content",
			Message: fmt.Sprintf("%d blobs share %s %s: %s%s", len(ids), key.kind, shortHash(key.hash), strings.Join(shown, ", "), moreSuffix(len(ids), len(shown))),
		})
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
	entriesDir := filepath.Join(v.Meta, "entries")
	items, err := os.ReadDir(entriesDir)
	if err != nil {
		s.add(SeverityError, "entries_dir", "", entriesDir, "cannot read entries: %v", err)
		return
	}
	for _, item := range items {
		if item.IsDir() || !strings.HasSuffix(item.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(item.Name(), ".json")
		s.entryIDs[id] = true
		if _, err := uuid.Parse(id); err != nil {
			s.add(SeverityWarn, "bad_entry_name", id, item.Name(), "entry filename is not a uuid")
		}
		e, err := v.LoadEntry(id)
		if err != nil {
			s.add(SeverityError, "bad_entry", id, item.Name(), "%v", err)
			continue
		}
		s.valid[id] = e
		s.checkEntry(e, opts)
	}

	treesDir := filepath.Join(v.Meta, "trees")
	if treeItems, err := os.ReadDir(treesDir); err == nil {
		for _, item := range treeItems {
			if item.IsDir() || !strings.HasSuffix(item.Name(), ".json") {
				continue
			}
			id := strings.TrimSuffix(item.Name(), ".json")
			if s.entryIDs[id] || s.treesMoved[id] {
				continue
			}
			path := filepath.Join(treesDir, item.Name())
			s.add(SeverityError, "orphan_tree", id, path, "tree manifest has no entry")
			if opts.Fix {
				s.quarantineTree(id, path)
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		s.add(SeverityError, "trees_dir", "", treesDir, "cannot read tree manifests: %v", err)
	}

	rootItems, err := os.ReadDir(v.Path)
	if err != nil {
		s.add(SeverityError, "vault_root", "", v.Path, "cannot read vault root: %v", err)
	} else {
		for _, item := range rootItems {
			name := item.Name()
			if name == MetaDir {
				continue
			}
			if _, err := uuid.Parse(name); err != nil {
				s.add(SeverityWarn, "unknown_root_entry", "", name, "unmanaged file or directory at vault root")
				continue
			}
			if s.entryIDs[name] {
				continue
			}
			path := filepath.Join(v.Path, name)
			s.add(SeverityError, "orphan_blob", name, path, "blob has no entry sidecar")
			if opts.Fix {
				s.quarantineBlob(name, path)
			}
		}
	}

	tmpDir := filepath.Join(v.Meta, "tmp")
	if tmpItems, err := os.ReadDir(tmpDir); err == nil {
		for _, item := range tmpItems {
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

func (s *doctorState) checkEntry(e *Entry, opts DoctorOptions) {
	v := s.v
	data := v.DataPath(e.ID)
	info, err := os.Lstat(data)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			s.add(SeverityError, "missing_blob", e.ID, data, "blob data is missing")
			if opts.Fix {
				s.quarantineMissingEntry(e.ID)
			}
		} else {
			s.add(SeverityError, "blob_stat", e.ID, data, "%v", err)
		}
		return
	}
	switch e.Kind {
	case KindFile:
		if !info.Mode().IsRegular() {
			s.add(SeverityError, "kind_mismatch", e.ID, data, "entry says file, data is not a regular file")
			return
		}
		if info.Size() != e.Size {
			s.add(SeverityError, "size_mismatch", e.ID, data, "size %d != expected %d", info.Size(), e.Size)
		}
		if uint32(info.Mode().Perm()) != e.Mode {
			s.add(SeverityWarn, "mode_mismatch", e.ID, data, "mode %04o != expected %04o", info.Mode().Perm(), e.Mode)
		}
		if opts.Deep {
			sum, err := HashFile(data)
			if err != nil {
				s.add(SeverityError, "hash_read", e.ID, data, "%v", err)
			} else if sum != e.SHA256 {
				s.add(SeverityError, "hash_mismatch", e.ID, data, "sha256 differs from metadata")
			}
		}
	case KindDir:
		if !info.IsDir() {
			s.add(SeverityError, "kind_mismatch", e.ID, data, "entry says directory, data is not a directory")
			return
		}
		tree, err := v.LoadTree(e.ID)
		if err != nil {
			s.add(SeverityError, "missing_tree", e.ID, v.TreePath(e.ID), "tree manifest: %v", err)
			return
		}
		if h := tree.Hash(); h != e.TreeSHA256 {
			s.add(SeverityError, "tree_hash_mismatch", e.ID, v.TreePath(e.ID), "tree manifest hash differs from metadata")
		}
		if tree.TotalSize() != e.Size {
			s.add(SeverityError, "tree_size_mismatch", e.ID, v.TreePath(e.ID), "tree size %d != expected %d", tree.TotalSize(), e.Size)
		}
		if tree.FileCount() != e.FileCount {
			s.add(SeverityError, "tree_count_mismatch", e.ID, v.TreePath(e.ID), "tree file count %d != expected %d", tree.FileCount(), e.FileCount)
		}
		if opts.Deep {
			actual, err := ScanTree(data, true)
			if err != nil {
				s.add(SeverityError, "tree_scan", e.ID, data, "%v", err)
				return
			}
			problems := CompareTrees(tree, actual, true)
			if len(problems) > 0 {
				limit := len(problems)
				if limit > 20 {
					limit = 20
				}
				for _, p := range problems[:limit] {
					s.add(SeverityError, "tree_mismatch", e.ID, data, "%s", p)
				}
				if len(problems) > limit {
					s.add(SeverityError, "tree_mismatch", e.ID, data, "... and %d more differences", len(problems)-limit)
				}
			}
		}
	}
}

func entryHash(e *Entry) string {
	if e.Kind == KindDir {
		return e.TreeSHA256
	}
	return e.SHA256
}

func shortHash(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	return h
}

func moreSuffix(total, shown int) string {
	if total <= shown {
		return ""
	}
	return fmt.Sprintf(" (+%d more)", total-shown)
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

func (s *doctorState) quarantineTree(id, path string) {
	dir := s.ensureQuarantine()
	dst := filepath.Join(dir, "trees", id+".json")
	_ = os.MkdirAll(filepath.Dir(dst), 0o700)
	if err := os.Rename(path, dst); err == nil {
		s.treesMoved[id] = true
		s.fixed++
	}
}

func (s *doctorState) quarantineBlob(id, path string) {
	dir := s.ensureQuarantine()
	dst := filepath.Join(dir, "blobs", id)
	_ = os.MkdirAll(filepath.Dir(dst), 0o700)
	if err := os.Rename(path, dst); err == nil {
		s.fixed++
	}
}

func (s *doctorState) quarantineMissingEntry(id string) {
	dir := s.ensureQuarantine()
	entryPath := s.v.EntryPath(id)
	dst := filepath.Join(dir, "entries", id+".json")
	_ = os.MkdirAll(filepath.Dir(dst), 0o700)
	if err := os.Rename(entryPath, dst); err == nil {
		s.fixed++
	}
	treePath := s.v.TreePath(id)
	if _, err := os.Stat(treePath); err == nil {
		treeDst := filepath.Join(dir, "trees", id+".json")
		_ = os.MkdirAll(filepath.Dir(treeDst), 0o700)
		if err := os.Rename(treePath, treeDst); err == nil {
			s.treesMoved[id] = true
			s.fixed++
		}
	}
}

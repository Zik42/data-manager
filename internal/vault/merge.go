package vault

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

type MergeOptions struct {
	DryRun bool
}

type MergeConflict struct {
	ID      string `json:"id,omitempty"`
	Name    string `json:"name,omitempty"`
	Message string `json:"message"`
}

type MergeResult struct {
	Target    string          `json:"target"`
	Sources   []string        `json:"sources"`
	Copied    int             `json:"copied"`
	Repaired  int             `json:"repaired"`
	Merged    int             `json:"merged"`
	Skipped   int             `json:"skipped"`
	Conflicts []MergeConflict `json:"conflicts"`
}

// Merge copies missing blobs from sources into target. It never overwrites
// content: the same UUID with different content is reported as a conflict.
func Merge(target *Vault, sources []*Vault, opts MergeOptions) (*MergeResult, error) {
	res := &MergeResult{Target: target.Path, Sources: []string{}, Conflicts: []MergeConflict{}}
	lock, err := target.Lock()
	if err != nil {
		return nil, err
	}
	defer target.Unlock(lock)

	for _, src := range sources {
		if src.Path == target.Path {
			continue
		}
		res.Sources = append(res.Sources, src.Path)
		entries, scanErrs := src.ScanEntries()
		for _, scanErr := range scanErrs {
			res.Conflicts = append(res.Conflicts, MergeConflict{Message: fmt.Sprintf("source %s: %v", src.Path, scanErr)})
		}
		for _, se := range entries {
			if err := mergeOne(target, src, se, opts, res); err != nil {
				res.Conflicts = append(res.Conflicts, MergeConflict{ID: se.ID, Name: se.Name, Message: err.Error()})
			}
		}
	}
	return res, nil
}

func mergeOne(target, src *Vault, se *Entry, opts MergeOptions, res *MergeResult) error {
	te, err := target.LoadEntry(se.ID)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("target entry %s is invalid: %w", se.ID, err)
	}
	if err == nil {
		if te.Kind != se.Kind {
			return errors.New("same id has different kinds")
		}
		if entryHash(te) != entryHash(se) {
			return errors.New("same id has different content")
		}
		targetData := target.DataPath(se.ID)
		info, statErr := os.Lstat(targetData)
		missing := errors.Is(statErr, os.ErrNotExist)
		if statErr != nil && !missing {
			return statErr
		}
		if !missing {
			if se.Kind == KindDir {
				if !info.IsDir() {
					return errors.New("target data has the wrong kind")
				}
			} else {
				if !info.Mode().IsRegular() {
					return errors.New("target data has the wrong kind")
				}
				if info.Size() != se.Size {
					return errors.New("target data size differs from metadata")
				}
			}
		}
		changed := AddTags(te, se.Tags)
		if te.Note == "" && se.Note != "" {
			te.Note = se.Note
			changed = true
		}
		repaired := false
		if missing {
			if !opts.DryRun {
				if err := copyBlob(target, src, se); err != nil {
					return fmt.Errorf("repair target data: %w", err)
				}
			}
			repaired = true
		}
		if opts.DryRun {
			if repaired {
				res.Repaired++
			}
			if changed {
				res.Merged++
			} else if !repaired {
				res.Skipped++
			}
			return nil
		}
		if repaired {
			res.Repaired++
		}
		if changed {
			if err := target.SaveEntry(te); err != nil {
				return err
			}
			res.Merged++
		} else if !repaired {
			res.Skipped++
		}
		return nil
	}

	// New blob in target.
	if opts.DryRun {
		res.Copied++
		return nil
	}
	if _, err := os.Lstat(target.DataPath(se.ID)); err == nil {
		return fmt.Errorf("target path %s already exists without a valid entry", target.DataPath(se.ID))
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := copyBlob(target, src, se); err != nil {
		return err
	}
	if err := target.SaveEntry(se); err != nil {
		_ = os.RemoveAll(target.DataPath(se.ID))
		_ = target.DeleteTree(se.ID)
		return err
	}
	res.Copied++
	return nil
}

func copyBlob(target, src *Vault, e *Entry) error {
	srcData := src.DataPath(e.ID)
	if err := os.MkdirAll(target.TmpDir(), 0o700); err != nil {
		return err
	}
	switch e.Kind {
	case KindFile:
		tmp := filepath.Join(target.TmpDir(), "merge-"+e.ID)
		_ = os.RemoveAll(tmp)
		size, sum, err := CopyFileHashed(srcData, tmp, 0o600)
		if err != nil {
			return err
		}
		if size != e.Size || sum != e.SHA256 {
			_ = os.Remove(tmp)
			return fmt.Errorf("source blob %s is corrupt", e.ID)
		}
		if err := os.Chmod(tmp, os.FileMode(e.Mode)); err != nil {
			_ = os.Remove(tmp)
			return err
		}
		if !e.CreatedAt.IsZero() {
			if err := os.Chtimes(tmp, time.Now(), e.CreatedAt); err != nil {
				_ = os.Remove(tmp)
				return err
			}
		}
		if err := os.MkdirAll(target.TmpDir(), 0o700); err != nil {
			_ = os.Remove(tmp)
			return err
		}
		if err := os.Rename(tmp, target.DataPath(e.ID)); err != nil {
			_ = os.Remove(tmp)
			return err
		}
		return nil
	case KindDir:
		tmp := filepath.Join(target.TmpDir(), "merge-"+e.ID)
		_ = os.RemoveAll(tmp)
		tree, err := BuildTree(srcData, tmp)
		if err != nil {
			_ = os.RemoveAll(tmp)
			return err
		}
		if tree.Hash() != e.TreeSHA256 {
			_ = os.RemoveAll(tmp)
			return fmt.Errorf("source directory %s is corrupt", e.ID)
		}
		if err := target.SaveTree(e.ID, tree); err != nil {
			_ = os.RemoveAll(tmp)
			return err
		}
		if err := os.Rename(tmp, target.DataPath(e.ID)); err != nil {
			_ = os.RemoveAll(tmp)
			_ = target.DeleteTree(e.ID)
			return err
		}
		return nil
	default:
		return fmt.Errorf("unknown kind %q", e.Kind)
	}
}

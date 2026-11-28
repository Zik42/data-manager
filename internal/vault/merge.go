package vault

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
	Merged    int             `json:"merged"`
	Skipped   int             `json:"skipped"`
	Conflicts []MergeConflict `json:"conflicts"`
}

// Merge copies missing wrapper directories from sources into target. Existing
// UUIDs are treated as the same blob: tags are unioned, the target name wins,
// and content is not compared (the v2 format does not store hashes).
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
	if err == nil {
		changed := AddTags(te, se.Tags)
		if te.Note == "" && se.Note != "" {
			te.Note = se.Note
			changed = true
		}
		if !changed {
			res.Skipped++
			return nil
		}
		if opts.DryRun {
			res.Merged++
			return nil
		}
		if err := target.SaveEntry(te); err != nil {
			return err
		}
		res.Merged++
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("target entry %s is invalid: %w", se.ID, err)
	}
	if _, err := os.Lstat(target.BlobPath(se.ID)); err == nil {
		return fmt.Errorf("target path %s already exists without a valid entry", target.BlobPath(se.ID))
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if opts.DryRun {
		res.Copied++
		return nil
	}
	if err := copyWrapper(target, src, se); err != nil {
		return err
	}
	res.Copied++
	return nil
}

func copyWrapper(target, src *Vault, se *Entry) error {
	if err := os.MkdirAll(target.TmpDir(), 0o700); err != nil {
		return err
	}
	temp := filepath.Join(target.TmpDir(), "merge-"+se.ID)
	_ = os.RemoveAll(temp)
	if err := os.Mkdir(temp, 0o700); err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	if _, _, err := CopyContent(src.ContentPath(se), filepath.Join(temp, se.Name)); err != nil {
		return err
	}
	if err := os.Rename(temp, target.BlobPath(se.ID)); err != nil {
		return err
	}
	if err := target.SaveEntry(se); err != nil {
		_ = os.RemoveAll(target.BlobPath(se.ID))
		return err
	}
	return nil
}

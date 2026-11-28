package vault

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/gabriel-vasile/mimetype"
)

// Export copies a blob out of the vault, preserving its original name, mode,
// mtime and (for directories) full tree.
func (v *Vault) Export(e *Entry, dest string, force bool) (string, error) {
	data := v.DataPath(e.ID)
	if _, err := os.Lstat(data); err != nil {
		return "", fmt.Errorf("blob data missing: %w", err)
	}

	target := dest
	if target == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		target = filepath.Join(cwd, e.Name)
	} else {
		info, err := os.Stat(target)
		if err == nil && info.IsDir() {
			target = filepath.Join(target, e.Name)
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	target, err := filepath.Abs(target)
	if err != nil {
		return "", err
	}
	realTarget := target
	if realParent, err := filepath.EvalSymlinks(filepath.Dir(target)); err == nil {
		realTarget = filepath.Join(realParent, filepath.Base(target))
	}
	if IsSubpath(v.Path, target) || IsSubpath(v.Path, realTarget) {
		return "", fmt.Errorf("refusing to export into the vault itself: %s", target)
	}
	if _, err := os.Lstat(target); err == nil {
		if !force {
			return "", fmt.Errorf("%s already exists (use --force to replace it)", target)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	parent := filepath.Dir(target)
	if info, err := os.Stat(parent); err != nil || !info.IsDir() {
		return "", fmt.Errorf("destination directory %s does not exist", parent)
	}
	tmpID, err := NewID()
	if err != nil {
		return "", err
	}

	switch e.Kind {
	case KindFile:
		tmp := filepath.Join(parent, ".data-export-"+tmpID)
		size, sum, err := CopyFileHashed(data, tmp, 0o600)
		if err == nil {
			err = os.Chmod(tmp, os.FileMode(e.Mode))
		}
		if err == nil && !e.CreatedAt.IsZero() {
			err = os.Chtimes(tmp, time.Now(), e.CreatedAt)
		}
		if err == nil {
			if size != e.Size || sum != e.SHA256 {
				err = fmt.Errorf("blob %s is corrupt: size/hash does not match metadata", e.ID)
			}
		}
		if err != nil {
			_ = os.Remove(tmp)
			return "", err
		}
		if force {
			if err := os.RemoveAll(target); err != nil {
				_ = os.Remove(tmp)
				return "", err
			}
		}
		if err := os.Rename(tmp, target); err != nil {
			_ = os.Remove(tmp)
			return "", err
		}
		return target, nil
	case KindDir:
		tmp := filepath.Join(parent, ".data-export-"+tmpID)
		tree, err := BuildTree(data, tmp)
		if err != nil {
			_ = os.RemoveAll(tmp)
			return "", err
		}
		if tree.Hash() != e.TreeSHA256 {
			_ = os.RemoveAll(tmp)
			return "", fmt.Errorf("directory blob %s is corrupt: tree hash does not match metadata", e.ID)
		}
		if force {
			if err := os.RemoveAll(target); err != nil {
				_ = os.RemoveAll(tmp)
				return "", err
			}
		}
		if err := os.Rename(tmp, target); err != nil {
			_ = os.RemoveAll(tmp)
			return "", err
		}
		return target, nil
	default:
		return "", fmt.Errorf("unknown entry kind %q", e.Kind)
	}
}

// Rehash recalculates size, MIME and content hashes after an intentional
// in-place edit of a blob.
func (v *Vault) Rehash(e *Entry) error {
	data := v.DataPath(e.ID)
	info, err := os.Lstat(data)
	if err != nil {
		return err
	}
	switch e.Kind {
	case KindFile:
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s is not a regular file", data)
		}
		sum, err := HashFile(data)
		if err != nil {
			return err
		}
		mt, err := mimetype.DetectFile(data)
		if err != nil {
			return err
		}
		e.Size = info.Size()
		e.SHA256 = sum
		e.MIME = mt.String()
		e.Mode = uint32(info.Mode().Perm())
		e.Ext = filepath.Ext(e.Name)
	case KindDir:
		if !info.IsDir() {
			return fmt.Errorf("%s is not a directory", data)
		}
		tree, err := ScanTree(data, true)
		if err != nil {
			return err
		}
		if err := v.SaveTree(e.ID, tree); err != nil {
			return err
		}
		e.Size = tree.TotalSize()
		e.TreeSHA256 = tree.Hash()
		e.FileCount = tree.FileCount()
		e.Mode = tree.RootMode
	default:
		return fmt.Errorf("unknown entry kind %q", e.Kind)
	}
	return v.SaveEntry(e)
}

// Remove soft-deletes a blob into .meta/trash, or deletes it permanently.
func (v *Vault) Remove(e *Entry, hard bool) error {
	data := v.DataPath(e.ID)
	trash := v.TrashPath(e.ID)
	tree := v.TreePath(e.ID)
	entry := v.EntryPath(e.ID)

	if hard {
		if err := os.RemoveAll(data); err != nil {
			return err
		}
		_ = os.Remove(tree)
		if err := os.Remove(entry); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}

	if _, err := os.Lstat(trash); err == nil {
		return fmt.Errorf("trash entry for %s already exists", e.ID)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(trash, 0o700); err != nil {
		return err
	}
	if err := os.Rename(data, filepath.Join(trash, "blob")); err != nil {
		_ = os.RemoveAll(trash)
		return err
	}
	if _, err := os.Stat(tree); err == nil {
		if err := os.Rename(tree, filepath.Join(trash, "tree.json")); err != nil {
			_ = os.Rename(filepath.Join(trash, "blob"), data)
			_ = os.RemoveAll(trash)
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		_ = os.Rename(filepath.Join(trash, "blob"), data)
		_ = os.RemoveAll(trash)
		return err
	}
	if err := os.Rename(entry, filepath.Join(trash, "entry.json")); err != nil {
		_ = os.Rename(filepath.Join(trash, "tree.json"), tree)
		_ = os.Rename(filepath.Join(trash, "blob"), data)
		_ = os.RemoveAll(trash)
		return err
	}
	return nil
}

func (v *Vault) LoadTrashEntry(id string) (*Entry, error) {
	b, err := os.ReadFile(filepath.Join(v.TrashPath(id), "entry.json"))
	if err != nil {
		return nil, err
	}
	var e Entry
	if err := json.Unmarshal(b, &e); err != nil {
		return nil, err
	}
	if e.ID != id {
		return nil, fmt.Errorf("trash entry id %s does not match %s", e.ID, id)
	}
	if err := e.Validate(); err != nil {
		return nil, err
	}
	return &e, nil
}

func (v *Vault) Restore(id string) (*Entry, error) {
	trash := v.TrashPath(id)
	e, err := v.LoadTrashEntry(id)
	if err != nil {
		return nil, err
	}
	data := v.DataPath(id)
	if _, err := os.Lstat(data); err == nil {
		return nil, fmt.Errorf("cannot restore %s: %s already exists", id, data)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	treeDst := v.TreePath(id)
	entryDst := v.EntryPath(id)
	if _, err := os.Lstat(entryDst); err == nil {
		return nil, fmt.Errorf("cannot restore %s: entry already exists", id)
	}
	trashTree := filepath.Join(trash, "tree.json")
	hasTree := false
	if _, err := os.Stat(trashTree); err == nil {
		hasTree = true
		if _, err := os.Lstat(treeDst); err == nil {
			return nil, fmt.Errorf("cannot restore %s: tree manifest already exists", id)
		}
	}
	if err := os.Rename(filepath.Join(trash, "blob"), data); err != nil {
		return nil, err
	}
	if hasTree {
		if err := os.Rename(trashTree, treeDst); err != nil {
			_ = os.Rename(data, filepath.Join(trash, "blob"))
			return nil, err
		}
	}
	if err := os.Rename(filepath.Join(trash, "entry.json"), entryDst); err != nil {
		_ = os.Rename(treeDst, filepath.Join(trash, "tree.json"))
		_ = os.Rename(data, filepath.Join(trash, "blob"))
		return nil, err
	}
	_ = os.Remove(trash)
	return e, nil
}

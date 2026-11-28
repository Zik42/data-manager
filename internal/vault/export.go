package vault

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Export copies a blob's content out, preserving its real name, mode and mtime.
func (v *Vault) Export(e *Entry, dest string, force bool) (string, error) {
	src := v.ContentPath(e)
	if _, err := os.Lstat(src); err != nil {
		return "", fmt.Errorf("blob content missing: %w", err)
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
	tmp := filepath.Join(parent, ".data-export-"+tmpID)
	if _, _, err := CopyContent(src, tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return "", err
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
}

// Rename renames the real root entry inside the wrapper.
func (v *Vault) Rename(e *Entry, name string) error {
	name, err := SanitizeName(name)
	if err != nil {
		return err
	}
	oldPath := v.ContentPath(e)
	newPath := filepath.Join(v.BlobPath(e.ID), name)
	if oldPath == newPath {
		return nil
	}
	if _, err := os.Lstat(newPath); err == nil {
		return fmt.Errorf("%s already exists", newPath)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(oldPath, newPath); err != nil {
		return err
	}
	e.Name = name
	if e.Kind == KindFile {
		e.Ext = filepath.Ext(name)
	} else {
		e.Ext = ""
	}
	return nil
}

// Remove soft-deletes the wrapper into .meta/trash, or deletes it permanently.
func (v *Vault) Remove(e *Entry, hard bool) error {
	wrapper := v.BlobPath(e.ID)
	trash := v.TrashPath(e.ID)
	if hard {
		if err := os.RemoveAll(wrapper); err != nil {
			return err
		}
		_ = v.DeleteEntry(e.ID)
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
	if err := os.Rename(wrapper, v.TrashBlobPath(e.ID)); err != nil {
		_ = os.RemoveAll(trash)
		return err
	}
	if _, err := os.Stat(v.EntryPath(e.ID)); err == nil {
		if err := os.Rename(v.EntryPath(e.ID), v.TrashEntryPath(e.ID)); err != nil {
			_ = os.Rename(v.TrashBlobPath(e.ID), wrapper)
			_ = os.RemoveAll(trash)
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		_ = os.Rename(v.TrashBlobPath(e.ID), wrapper)
		_ = os.RemoveAll(trash)
		return err
	}
	return nil
}

func (v *Vault) LoadTrashEntry(id string) (*Entry, error) {
	return loadEntryAt(id, v.TrashBlobPath(id), v.TrashEntryPath(id))
}

func (v *Vault) Restore(id string) (*Entry, error) {
	e, err := v.LoadTrashEntry(id)
	if err != nil {
		return nil, err
	}
	wrapper := v.BlobPath(id)
	if _, err := os.Lstat(wrapper); err == nil {
		return nil, fmt.Errorf("cannot restore %s: %s already exists", id, wrapper)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	entryDst := v.EntryPath(id)
	if _, err := os.Lstat(entryDst); err == nil {
		return nil, fmt.Errorf("cannot restore %s: entry already exists", id)
	}
	if err := os.Rename(v.TrashBlobPath(id), wrapper); err != nil {
		return nil, err
	}
	if _, err := os.Stat(v.TrashEntryPath(id)); err == nil {
		if err := os.Rename(v.TrashEntryPath(id), entryDst); err != nil {
			_ = os.Rename(wrapper, v.TrashBlobPath(id))
			return nil, err
		}
	}
	_ = os.RemoveAll(v.TrashPath(id))
	return e, nil
}

package vault

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// AdoptOptions describes how an existing file or directory is wrapped into a
// blob. Adopt never copies content: it renames the source into the vault, so
// the source and the vault must live on the same filesystem.
type AdoptOptions struct {
	Name string
	Tags []string
	Note string
}

// AdoptResult is the result of wrapping an existing path into a blob.
type AdoptResult struct {
	Entry  *Entry
	Vault  *Vault
	Source string
}

// AdoptPath moves src into the vault as <uuid>/<name> without copying it.
//
// The source keeps its real name, mode and mtime. Adopt is meant for turning
// an existing data directory (for example an app directory) into a blob.
// Anything inside a registered vault is rejected, as are symlinks and special
// files.
func (v *Vault) AdoptPath(src string, opts AdoptOptions) (_ *AdoptResult, err error) {
	srcAbs, err := filepath.Abs(src)
	if err != nil {
		return nil, err
	}
	srcAbs = filepath.Clean(srcAbs)

	info, err := os.Lstat(srcAbs)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("refusing to adopt symlink %s; use `data import --move`", src)
	}
	if !info.Mode().IsRegular() && !info.IsDir() {
		return nil, fmt.Errorf("%s is not a regular file or directory", src)
	}

	realSrc := srcAbs
	if resolved, err := filepath.EvalSymlinks(srcAbs); err == nil {
		realSrc = resolved
	}
	if IsSubpath(v.Path, realSrc) {
		return nil, fmt.Errorf("refusing to adopt %s: it is inside vault %s", src, v.Path)
	}
	if info.IsDir() && IsSubpath(realSrc, v.Path) {
		return nil, fmt.Errorf("refusing to adopt %s: the vault %s is inside it", src, v.Path)
	}

	name := strings.TrimSpace(opts.Name)
	if name == "" {
		name = filepath.Base(srcAbs)
	}
	name, err = SanitizeName(name)
	if err != nil {
		return nil, err
	}

	id, err := NewID()
	if err != nil {
		return nil, err
	}
	final := v.BlobPath(id)
	if _, err := os.Lstat(final); err == nil {
		return nil, fmt.Errorf("uuid collision at %s", final)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	if same, sameErr := sameFilesystem(srcAbs, v.Path); sameErr == nil && !same {
		return nil, fmt.Errorf("refusing to adopt %s: source and vault are on different filesystems; use `data import --move`", src)
	}

	if err := os.Mkdir(final, 0o700); err != nil {
		return nil, err
	}
	child := filepath.Join(final, name)
	if err := os.Rename(srcAbs, child); err != nil {
		_ = os.Remove(final)
		return nil, fmt.Errorf("adopt %s: %w (source and vault must be on the same filesystem; use `data import --move` otherwise)", src, err)
	}

	rollback := func() {
		if rbErr := os.Rename(child, srcAbs); rbErr != nil {
			// Keep the data in the blob instead of deleting it.
			return
		}
		_ = os.Remove(final)
	}

	var size int64
	var files int
	if info.IsDir() {
		size, files, err = DirStats(child)
		if err != nil {
			rollback()
			return nil, err
		}
	} else {
		size = info.Size()
	}

	now := time.Now().UTC()
	e := &Entry{
		Version:    FormatVersion,
		ID:         id,
		Name:       name,
		Kind:       KindFile,
		Size:       size,
		FileCount:  files,
		Mode:       uint32(info.Mode().Perm()),
		CreatedAt:  info.ModTime(),
		ImportedAt: now,
		Tags:       NormalizeTags(opts.Tags),
		Note:       strings.TrimSpace(opts.Note),
	}
	if info.IsDir() {
		e.Kind = KindDir
		e.FileCount = files
	} else {
		e.Ext = filepath.Ext(name)
	}
	if e.CreatedAt.IsZero() {
		e.CreatedAt = now
	}
	if err := v.SaveEntry(e); err != nil {
		rollback()
		return nil, err
	}
	return &AdoptResult{Entry: e, Vault: v, Source: srcAbs}, nil
}

// UnadoptResult is the result of moving a blob back out of the vault.
type UnadoptResult struct {
	Entry       *Entry
	Vault       *Vault
	Destination string
	Warnings    []string
}

// Unadopt moves a blob's root entry back to dest and removes the wrapper.
//
// dest is the exact destination path and must not exist. The blob and dest
// must be on the same filesystem. The sidecar is removed after the content is
// back in place; a failure to remove it is reported as a warning because the
// data itself is already safe.
func (v *Vault) Unadopt(id, dest string) (*UnadoptResult, error) {
	e, err := v.LoadEntry(id)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(dest) == "" {
		return nil, errors.New("destination path must not be empty")
	}
	destAbs, err := filepath.Abs(dest)
	if err != nil {
		return nil, err
	}
	destAbs = filepath.Clean(destAbs)
	if IsSubpath(v.Path, destAbs) {
		return nil, fmt.Errorf("refusing to unadopt %s into vault %s", id, v.Path)
	}
	if _, err := os.Lstat(destAbs); err == nil {
		return nil, fmt.Errorf("destination already exists: %s", destAbs)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(destAbs), 0o700); err != nil {
		return nil, err
	}
	if same, sameErr := sameFilesystem(v.BlobPath(e.ID), filepath.Dir(destAbs)); sameErr == nil && !same {
		return nil, fmt.Errorf("refusing to unadopt %s: blob and destination are on different filesystems; use `data export`", id)
	}

	child := v.ContentPath(e)
	if err := os.Rename(child, destAbs); err != nil {
		return nil, fmt.Errorf("unadopt %s: %w (blob and destination must be on the same filesystem; use `data export` otherwise)", id, err)
	}
	if err := os.Remove(v.BlobPath(e.ID)); err != nil {
		// Put the content back so the vault stays consistent.
		_ = os.Rename(destAbs, child)
		return nil, err
	}
	res := &UnadoptResult{Entry: e, Vault: v, Destination: destAbs}
	if err := v.DeleteEntry(e.ID); err != nil {
		res.Warnings = append(res.Warnings, fmt.Sprintf("content moved, but sidecar %s was not removed: %v", v.EntryPath(e.ID), err))
	}
	return res, nil
}

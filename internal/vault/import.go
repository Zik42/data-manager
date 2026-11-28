package vault

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type ImportOptions struct {
	Name string
	Tags []string
	Note string
	Move bool
}

type ImportResult struct {
	Entry    *Entry
	Vault    *Vault
	Warnings []string
}

type prepared struct {
	id        string
	kind      Kind
	tempPath  string
	name      string
	size      int64
	fileCount int
	mode      uint32
	createdAt time.Time
}

// ImportPath imports a regular file or a directory tree. The content is stored
// as <uuid>/<name> inside the vault.
func (v *Vault) ImportPath(src string, opts ImportOptions) (*ImportResult, error) {
	srcAbs, err := filepath.Abs(src)
	if err != nil {
		return nil, err
	}
	realSrc := srcAbs
	if resolved, err := filepath.EvalSymlinks(srcAbs); err == nil {
		realSrc = resolved
	}
	if IsSubpath(v.Path, realSrc) {
		return nil, fmt.Errorf("refusing to import %s: it is inside vault %s", src, v.Path)
	}
	info, err := os.Stat(realSrc)
	if err != nil {
		return nil, err
	}
	if info.IsDir() && IsSubpath(realSrc, v.Path) {
		return nil, fmt.Errorf("refusing to import %s: the vault %s is inside it", src, v.Path)
	}
	name := opts.Name
	if name == "" {
		name = filepath.Base(srcAbs)
	}
	name, err = SanitizeName(name)
	if err != nil {
		return nil, err
	}

	var p *prepared
	switch {
	case info.Mode().IsRegular():
		p, err = v.prepareFile(realSrc, name, info)
	case info.IsDir():
		p, err = v.prepareDir(realSrc, name, info)
	default:
		err = fmt.Errorf("%s is not a regular file or directory", src)
	}
	if err != nil {
		return nil, err
	}
	return v.finishPrepared(srcAbs, p, opts)
}

func (v *Vault) ImportReader(r io.Reader, name string, opts ImportOptions) (*ImportResult, error) {
	if name == "" {
		name = "stdin"
	}
	name, err := SanitizeName(name)
	if err != nil {
		return nil, err
	}
	p, err := v.prepareReader(r, name)
	if err != nil {
		return nil, err
	}
	return v.finishPrepared("", p, opts)
}

func (v *Vault) newTempWrapper(id string) (string, error) {
	if err := os.MkdirAll(v.TmpDir(), 0o700); err != nil {
		return "", err
	}
	temp := filepath.Join(v.TmpDir(), "import-"+id)
	if err := os.Mkdir(temp, 0o700); err != nil {
		return "", err
	}
	return temp, nil
}

func (v *Vault) prepareFile(src, name string, info os.FileInfo) (_ *prepared, err error) {
	id, err := NewID()
	if err != nil {
		return nil, err
	}
	temp, err := v.newTempWrapper(id)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(temp)
		}
	}()
	dst := filepath.Join(temp, name)
	size, err := CopyFile(src, dst, 0o600)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(dst, info.Mode().Perm()); err != nil {
		return nil, err
	}
	if err := os.Chtimes(dst, time.Now(), info.ModTime()); err != nil {
		return nil, err
	}
	return &prepared{
		id:        id,
		kind:      KindFile,
		tempPath:  temp,
		name:      name,
		size:      size,
		fileCount: 0,
		mode:      uint32(info.Mode().Perm()),
		createdAt: info.ModTime(),
	}, nil
}

func (v *Vault) prepareReader(r io.Reader, name string) (_ *prepared, err error) {
	id, err := NewID()
	if err != nil {
		return nil, err
	}
	temp, err := v.newTempWrapper(id)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(temp)
		}
	}()
	dst := filepath.Join(temp, name)
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	n, copyErr := io.Copy(out, r)
	if copyErr == nil {
		copyErr = out.Sync()
	}
	closeErr := out.Close()
	if copyErr != nil {
		return nil, copyErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	return &prepared{
		id:        id,
		kind:      KindFile,
		tempPath:  temp,
		name:      name,
		size:      n,
		fileCount: 0,
		mode:      0o600,
		createdAt: time.Now().UTC(),
	}, nil
}

func (v *Vault) prepareDir(src, name string, info os.FileInfo) (_ *prepared, err error) {
	id, err := NewID()
	if err != nil {
		return nil, err
	}
	temp, err := v.newTempWrapper(id)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(temp)
		}
	}()
	size, files, err := CopyTree(src, filepath.Join(temp, name))
	if err != nil {
		return nil, err
	}
	return &prepared{
		id:        id,
		kind:      KindDir,
		tempPath:  temp,
		name:      name,
		size:      size,
		fileCount: files,
		mode:      uint32(info.Mode().Perm()),
		createdAt: info.ModTime(),
	}, nil
}

func (v *Vault) finishPrepared(src string, p *prepared, opts ImportOptions) (*ImportResult, error) {
	final := v.BlobPath(p.id)
	if _, err := os.Lstat(final); err == nil {
		return nil, fmt.Errorf("uuid collision at %s", final)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err := os.Rename(p.tempPath, final); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	e := &Entry{
		Version:    FormatVersion,
		ID:         p.id,
		Name:       p.name,
		Kind:       p.kind,
		Size:       p.size,
		FileCount:  p.fileCount,
		Mode:       p.mode,
		CreatedAt:  p.createdAt,
		ImportedAt: now,
		Tags:       NormalizeTags(opts.Tags),
		Note:       strings.TrimSpace(opts.Note),
	}
	if e.Kind == KindFile {
		e.Ext = filepath.Ext(e.Name)
	}
	if e.CreatedAt.IsZero() {
		e.CreatedAt = now
	}
	if err := v.SaveEntry(e); err != nil {
		_ = os.RemoveAll(final)
		return nil, err
	}
	res := &ImportResult{Entry: e, Vault: v}
	res.Warnings = append(res.Warnings, removeSource(src, opts.Move)...)
	return res, nil
}

func removeSource(src string, move bool) []string {
	if !move || src == "" {
		return nil
	}
	if err := os.RemoveAll(src); err != nil {
		return []string{fmt.Sprintf("imported, but could not remove source %s: %v", src, err)}
	}
	return nil
}

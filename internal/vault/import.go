package vault

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gabriel-vasile/mimetype"
)

type ImportOptions struct {
	Name         string
	Tags         []string
	Note         string
	Move         bool
	Dedupe       bool
	SearchVaults []*Vault
}

type ImportResult struct {
	Entry    *Entry
	Vault    *Vault
	Deduped  bool
	Warnings []string
}

type prepared struct {
	id         string
	kind       Kind
	tempPath   string
	name       string
	ext        string
	mime       string
	size       int64
	sha256     string
	tree       *Tree
	treeSHA256 string
	fileCount  int
	mode       uint32
	createdAt  time.Time
}

// ImportPath imports a regular file or a directory tree. Directories are
// copied as a single UUID-named directory "blob", preserving their contents.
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

// ImportReader imports data from stdin or another reader. The name is required
// for a useful display name; it defaults to "stdin".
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

func (v *Vault) prepareFile(src, name string, info os.FileInfo) (_ *prepared, err error) {
	id, err := NewID()
	if err != nil {
		return nil, err
	}
	temp := filepath.Join(v.TmpDir(), "import-"+id)
	defer func() {
		if err != nil {
			_ = os.RemoveAll(temp)
		}
	}()
	size, sum, err := CopyFileHashed(src, temp, 0o600)
	if err != nil {
		return nil, err
	}
	mt, err := mimetype.DetectFile(temp)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(temp, info.Mode().Perm()); err != nil {
		return nil, err
	}
	if err := os.Chtimes(temp, time.Now(), info.ModTime()); err != nil {
		return nil, err
	}
	return &prepared{
		id:        id,
		kind:      KindFile,
		tempPath:  temp,
		name:      name,
		ext:       filepath.Ext(name),
		mime:      mt.String(),
		size:      size,
		sha256:    sum,
		mode:      uint32(info.Mode().Perm()),
		createdAt: info.ModTime(),
	}, nil
}

func (v *Vault) prepareReader(r io.Reader, name string) (_ *prepared, err error) {
	id, err := NewID()
	if err != nil {
		return nil, err
	}
	temp := filepath.Join(v.TmpDir(), "import-"+id)
	defer func() {
		if err != nil {
			_ = os.RemoveAll(temp)
		}
	}()
	out, err := os.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(out, h), r)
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
	mt, err := mimetype.DetectFile(temp)
	if err != nil {
		return nil, err
	}
	return &prepared{
		id:        id,
		kind:      KindFile,
		tempPath:  temp,
		name:      name,
		ext:       filepath.Ext(name),
		mime:      mt.String(),
		size:      n,
		sha256:    hex.EncodeToString(h.Sum(nil)),
		mode:      0o600,
		createdAt: time.Now().UTC(),
	}, nil
}

func (v *Vault) prepareDir(src, name string, info os.FileInfo) (_ *prepared, err error) {
	id, err := NewID()
	if err != nil {
		return nil, err
	}
	temp := filepath.Join(v.TmpDir(), "import-"+id)
	defer func() {
		if err != nil {
			_ = os.RemoveAll(temp)
		}
	}()
	tree, err := BuildTree(src, temp)
	if err != nil {
		return nil, err
	}
	return &prepared{
		id:         id,
		kind:       KindDir,
		tempPath:   temp,
		name:       name,
		size:       tree.TotalSize(),
		tree:       tree,
		treeSHA256: tree.Hash(),
		fileCount:  tree.FileCount(),
		mode:       tree.RootMode,
		createdAt:  info.ModTime(),
	}, nil
}

func (v *Vault) finishPrepared(src string, p *prepared, opts ImportOptions) (*ImportResult, error) {
	committed := false
	defer func() {
		if !committed {
			_ = os.RemoveAll(p.tempPath)
		}
	}()

	hash := p.sha256
	if p.kind == KindDir {
		hash = p.treeSHA256
	}
	if opts.Dedupe {
		search := opts.SearchVaults
		if len(search) == 0 {
			search = []*Vault{v}
		}
		if locs := FindByHash(search, p.kind, hash); len(locs) > 0 {
			chosen := locs[0]
			for _, loc := range locs {
				if loc.Vault.Path == v.Path {
					chosen = loc
					break
				}
			}
			changed := false
			if len(opts.Tags) > 0 {
				changed = AddTags(chosen.Entry, opts.Tags) || changed
			}
			if opts.Note != "" && chosen.Entry.Note == "" {
				chosen.Entry.Note = opts.Note
				changed = true
			}
			if changed {
				lock, err := chosen.Vault.Lock()
				if err != nil {
					return nil, err
				}
				err = chosen.Vault.SaveEntry(chosen.Entry)
				chosen.Vault.Unlock(lock)
				if err != nil {
					return nil, err
				}
			}
			_ = os.RemoveAll(p.tempPath)
			committed = true
			res := &ImportResult{Entry: chosen.Entry, Vault: chosen.Vault, Deduped: true}
			res.Warnings = append(res.Warnings, removeSource(src, opts.Move)...)
			return res, nil
		}
	}

	final := v.DataPath(p.id)
	if _, err := os.Lstat(final); err == nil {
		return nil, fmt.Errorf("uuid collision at %s", final)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	if p.kind == KindDir {
		if err := v.SaveTree(p.id, p.tree); err != nil {
			return nil, err
		}
	}
	if err := os.Rename(p.tempPath, final); err != nil {
		if p.kind == KindDir {
			_ = v.DeleteTree(p.id)
		}
		return nil, err
	}
	now := time.Now().UTC()
	e := &Entry{
		Version:    FormatVersion,
		ID:         p.id,
		Kind:       p.kind,
		Name:       p.name,
		Ext:        p.ext,
		MIME:       p.mime,
		Size:       p.size,
		SHA256:     p.sha256,
		TreeSHA256: p.treeSHA256,
		FileCount:  p.fileCount,
		Mode:       p.mode,
		CreatedAt:  p.createdAt,
		ImportedAt: now,
		Tags:       NormalizeTags(opts.Tags),
		Note:       strings.TrimSpace(opts.Note),
	}
	if e.CreatedAt.IsZero() {
		e.CreatedAt = now
	}
	if err := v.SaveEntry(e); err != nil {
		_ = os.RemoveAll(final)
		if p.kind == KindDir {
			_ = v.DeleteTree(p.id)
		}
		return nil, err
	}
	committed = true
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

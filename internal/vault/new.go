package vault

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// NewEmpty creates a new empty file or directory blob. Its display name is the
// same string as its id, so the UUID is also the human-visible filename.
func (v *Vault) NewEmpty(kind Kind, tags []string, note string) (_ *ImportResult, err error) {
	if kind != KindFile && kind != KindDir {
		return nil, fmt.Errorf("invalid kind %q", kind)
	}
	id, err := NewID()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(v.TmpDir(), 0o700); err != nil {
		return nil, err
	}
	temp := filepath.Join(v.TmpDir(), "import-"+id)
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(temp)
		}
	}()

	now := time.Now().UTC()
	p := &prepared{
		id:        id,
		kind:      kind,
		tempPath:  temp,
		name:      id,
		createdAt: now,
	}
	switch kind {
	case KindFile:
		f, err := os.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return nil, err
		}
		if err := f.Close(); err != nil {
			return nil, err
		}
		sum, err := HashFile(temp)
		if err != nil {
			return nil, err
		}
		p.size = 0
		p.sha256 = sum
		p.mime = "inode/x-empty"
		p.mode = 0o600
	case KindDir:
		if err := os.Mkdir(temp, 0o700); err != nil {
			return nil, err
		}
		tree := &Tree{
			Version:   FormatVersion,
			RootMode:  0o700,
			RootMTime: now,
			Entries:   []TreeEntry{},
		}
		p.tree = tree
		p.treeSHA256 = tree.Hash()
		p.mode = 0o700
	}

	res, err := v.finishPrepared("", p, ImportOptions{Tags: tags, Note: note})
	if err != nil {
		return nil, err
	}
	cleanup = false
	return res, nil
}

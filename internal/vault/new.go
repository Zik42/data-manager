package vault

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// NewEmpty creates a new empty file or directory blob. If name is empty, the
// root entry name is the same string as its id.
func (v *Vault) NewEmpty(kind Kind, name string, tags []string, note string) (_ *ImportResult, err error) {
	if kind != KindFile && kind != KindDir {
		return nil, fmt.Errorf("invalid kind %q", kind)
	}
	id, err := NewID()
	if err != nil {
		return nil, err
	}
	if name == "" {
		name = id
	}
	name, err = SanitizeName(name)
	if err != nil {
		return nil, err
	}
	temp, err := v.newTempWrapper(id)
	if err != nil {
		return nil, err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(temp)
		}
	}()
	now := time.Now().UTC()
	child := filepath.Join(temp, name)
	switch kind {
	case KindFile:
		f, err := os.OpenFile(child, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return nil, err
		}
		if err := f.Close(); err != nil {
			return nil, err
		}
	case KindDir:
		if err := os.Mkdir(child, 0o700); err != nil {
			return nil, err
		}
	}
	p := &prepared{
		id:        id,
		kind:      kind,
		tempPath:  temp,
		name:      name,
		size:      0,
		mode:      0o600,
		createdAt: now,
	}
	if kind == KindDir {
		p.mode = 0o700
	}
	res, err := v.finishPrepared("", p, ImportOptions{Tags: tags, Note: note})
	if err != nil {
		return nil, err
	}
	cleanup = false
	return res, nil
}

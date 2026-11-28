package vault

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gofrs/flock"
	"github.com/google/uuid"

	cfg "github.com/Zik42/data-manager/internal/config"
)

const (
	FormatVersion = 2
	MetaDir       = ".meta"
)

type VaultConfig struct {
	Version   int       `json:"version"`
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

type Vault struct {
	Path   string
	Meta   string
	Config VaultConfig
}

// Init creates (or opens) a vault and returns it. The bool reports whether the
// vault was created by this call.
func Init(path, name string) (*Vault, bool, error) {
	p, err := cfg.Canonical(path)
	if err != nil {
		return nil, false, err
	}
	info, err := os.Stat(p)
	switch {
	case err == nil && !info.IsDir():
		return nil, false, fmt.Errorf("%s is not a directory", p)
	case err != nil && !errors.Is(err, os.ErrNotExist):
		return nil, false, err
	}

	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(p, 0o700); err != nil {
			return nil, false, fmt.Errorf("create vault: %w", err)
		}
	}

	meta := filepath.Join(p, MetaDir)
	if _, err := os.Stat(filepath.Join(meta, "config.json")); err == nil {
		v, err := Open(p)
		if err != nil {
			return nil, false, err
		}
		return v, false, nil
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, false, err
	}
	if info, err := os.Stat(meta); err == nil {
		if info.IsDir() {
			// An empty .meta is harmless; a partial one is repaired by init.
			if entries, err := os.ReadDir(meta); err == nil && len(entries) > 0 {
				return nil, false, fmt.Errorf("%s exists but %s/config.json is missing", meta, meta)
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, false, err
	}

	for _, dir := range []string{
		meta,
		filepath.Join(meta, "entries"),
		filepath.Join(meta, "trash"),
		filepath.Join(meta, "tmp"),
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, false, fmt.Errorf("create metadata directory %s: %w", dir, err)
		}
	}

	id, err := uuid.NewV7()
	if err != nil {
		return nil, false, err
	}
	if name == "" {
		name = filepath.Base(p)
		if name == "." || name == string(filepath.Separator) {
			name = "vault"
		}
	}
	if _, err := SanitizeName(name); err != nil {
		name = "vault"
	}
	vc := VaultConfig{
		Version:   FormatVersion,
		ID:        id.String(),
		Name:      name,
		CreatedAt: time.Now().UTC(),
	}
	if err := writeVaultConfig(meta, vc); err != nil {
		return nil, false, err
	}
	v := &Vault{Path: p, Meta: meta, Config: vc}
	return v, true, nil
}

func Open(path string) (*Vault, error) {
	p, err := cfg.Canonical(path)
	if err != nil {
		return nil, err
	}
	meta := filepath.Join(p, MetaDir)
	b, err := os.ReadFile(filepath.Join(meta, "config.json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%s is not a data vault (missing %s/config.json)", p, MetaDir)
		}
		return nil, err
	}
	var vc VaultConfig
	if err := json.Unmarshal(b, &vc); err != nil {
		return nil, fmt.Errorf("parse vault config: %w", err)
	}
	if vc.Version == 0 {
		vc.Version = FormatVersion
	}
	if vc.Version == 1 {
		return nil, fmt.Errorf("vault %s uses format 1; run `data migrate`", p)
	}
	if vc.Version != FormatVersion {
		return nil, fmt.Errorf("unsupported vault format %d in %s", vc.Version, p)
	}
	if _, err := uuid.Parse(vc.ID); err != nil {
		return nil, fmt.Errorf("invalid vault id %q: %w", vc.ID, err)
	}
	return &Vault{Path: p, Meta: meta, Config: vc}, nil
}

func IsVault(path string) bool {
	_, err := Open(path)
	return err == nil
}

func writeVaultConfig(meta string, vc VaultConfig) error {
	b, err := json.MarshalIndent(vc, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return cfg.WriteFileAtomic(filepath.Join(meta, "config.json"), b, 0o600)
}

func (v *Vault) Name() string {
	if v.Config.Name != "" {
		return v.Config.Name
	}
	return filepath.Base(v.Path)
}

func (v *Vault) MetaPath(parts ...string) string {
	elems := append([]string{v.Meta}, parts...)
	return filepath.Join(elems...)
}

func (v *Vault) BlobPath(id string) string {
	return filepath.Join(v.Path, id)
}

func (v *Vault) ContentPath(e *Entry) string {
	return filepath.Join(v.BlobPath(e.ID), e.Name)
}

func (v *Vault) EntryPath(id string) string {
	return filepath.Join(v.Meta, "entries", id+".json")
}

func (v *Vault) TrashPath(id string) string {
	return filepath.Join(v.Meta, "trash", id)
}

func (v *Vault) TrashBlobPath(id string) string {
	return filepath.Join(v.TrashPath(id), "blob")
}

func (v *Vault) TrashEntryPath(id string) string {
	return filepath.Join(v.TrashPath(id), "entry.json")
}

func (v *Vault) TmpDir() string {
	return filepath.Join(v.Meta, "tmp")
}

// Lock acquires an exclusive vault lock. It blocks until the lock is available.
func (v *Vault) Lock() (*flock.Flock, error) {
	f := flock.New(filepath.Join(v.Meta, "lock"))
	if err := f.Lock(); err != nil {
		return nil, fmt.Errorf("lock vault %s: %w", v.Path, err)
	}
	return f, nil
}

func (v *Vault) Unlock(f *flock.Flock) {
	if f != nil {
		_ = f.Unlock()
	}
}

// SanitizeName turns a user supplied display name into a safe single path
// component. Slashes and control characters are rejected.
func SanitizeName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("name must not be empty")
	}
	if name == "." || name == ".." || strings.ContainsAny(name, `/\`) || strings.ContainsRune(name, 0) {
		return "", fmt.Errorf("invalid name %q", name)
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("name contains a control character")
		}
	}
	return name, nil
}

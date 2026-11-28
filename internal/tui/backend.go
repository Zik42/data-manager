package tui

import (
	"fmt"
	"path/filepath"

	cfg "github.com/Zik42/data-manager/internal/config"
	"github.com/Zik42/data-manager/internal/vault"
)

type Backend struct {
	Cfg     *cfg.Config
	Vaults  []*vault.Vault
	Default *vault.Vault
}

type item struct {
	Vault *vault.Vault
	Entry *vault.Entry
}

func (b *Backend) load() ([]item, []error) {
	byID := make(map[string]item)
	var warnings []error
	for _, v := range b.Vaults {
		entries, errs := v.ScanEntries()
		warnings = append(warnings, errs...)
		for _, e := range entries {
			_, exists := byID[e.ID]
			if !exists || (b.Default != nil && v.Path == b.Default.Path) {
				byID[e.ID] = item{Vault: v, Entry: e}
			}
		}
	}
	out := make([]item, 0, len(byID))
	for _, it := range byID {
		out = append(out, it)
	}
	return out, warnings
}

func (b *Backend) target() (*vault.Vault, error) {
	if b.Default != nil {
		return b.Default, nil
	}
	if len(b.Vaults) > 0 {
		b.Default = b.Vaults[0]
		return b.Default, nil
	}
	return nil, fmt.Errorf("no usable vaults")
}

func (b *Backend) importPath(path string) (item, error) {
	expanded, err := cfg.ExpandPath(path)
	if err != nil {
		return item{}, err
	}
	if expanded == "" {
		return item{}, fmt.Errorf("empty path")
	}
	target, err := b.target()
	if err != nil {
		return item{}, err
	}
	res, err := target.ImportPath(expanded, vault.ImportOptions{})
	if err != nil {
		return item{}, err
	}
	return item{Vault: res.Vault, Entry: res.Entry}, nil
}

func (b *Backend) newEmpty(kind vault.Kind) (item, error) {
	target, err := b.target()
	if err != nil {
		return item{}, err
	}
	res, err := target.NewEmpty(kind, "", nil, "")
	if err != nil {
		return item{}, err
	}
	return item{Vault: res.Vault, Entry: res.Entry}, nil
}

func (b *Backend) remove(it item, hard bool) error {
	lock, err := it.Vault.Lock()
	if err != nil {
		return err
	}
	defer it.Vault.Unlock(lock)
	entry, err := it.Vault.LoadEntry(it.Entry.ID)
	if err != nil {
		return err
	}
	return it.Vault.Remove(entry, hard)
}

func (b *Backend) restore(v *vault.Vault, id string) error {
	lock, err := v.Lock()
	if err != nil {
		return err
	}
	defer v.Unlock(lock)
	_, err = v.Restore(id)
	return err
}

func (b *Backend) update(it item, change func(*vault.Entry)) (*vault.Entry, error) {
	lock, err := it.Vault.Lock()
	if err != nil {
		return nil, err
	}
	defer it.Vault.Unlock(lock)
	entry, err := it.Vault.LoadEntry(it.Entry.ID)
	if err != nil {
		return nil, err
	}
	change(entry)
	if err := it.Vault.SaveEntry(entry); err != nil {
		return nil, err
	}
	return entry, nil
}

func (b *Backend) rename(it item, name string) (*vault.Entry, error) {
	name, err := vault.SanitizeName(name)
	if err != nil {
		return nil, err
	}
	return b.update(it, func(e *vault.Entry) {
		e.Name = name
		if e.Kind == vault.KindFile {
			e.Ext = filepath.Ext(name)
		} else {
			e.Ext = ""
		}
	})
}

func (b *Backend) setTags(it item, tags []string) (*vault.Entry, error) {
	tags = vault.NormalizeTags(tags)
	return b.update(it, func(e *vault.Entry) { e.Tags = tags })
}

func (b *Backend) setNote(it item, note string) (*vault.Entry, error) {
	return b.update(it, func(e *vault.Entry) { e.Note = note })
}

func (b *Backend) export(it item, dest string) (string, error) {
	if dest != "" {
		expanded, err := cfg.ExpandPath(dest)
		if err != nil {
			return "", err
		}
		dest = expanded
	}
	return it.Vault.Export(it.Entry, dest, false)
}

func (b *Backend) rehash(it item) (*vault.Entry, error) {
	lock, err := it.Vault.Lock()
	if err != nil {
		return nil, err
	}
	defer it.Vault.Unlock(lock)
	entry, err := it.Vault.LoadEntry(it.Entry.ID)
	if err != nil {
		return nil, err
	}
	if err := it.Vault.Rehash(entry); err != nil {
		return nil, err
	}
	return entry, nil
}

func (b *Backend) cycleDefault() (string, error) {
	if len(b.Vaults) == 0 {
		return "", fmt.Errorf("no usable vaults")
	}
	index := 0
	if b.Default != nil {
		for i, v := range b.Vaults {
			if v.Path == b.Default.Path {
				index = i
				break
			}
		}
	}
	next := 0
	if b.Default != nil {
		next = (index + 1) % len(b.Vaults)
	}
	b.Default = b.Vaults[next]
	if b.Cfg != nil {
		b.Cfg.DefaultVault = b.Default.Path
		if err := b.Cfg.Save(); err != nil {
			return b.Default.Name(), err
		}
	}
	return b.Default.Name(), nil
}

func (b *Backend) defaultName() string {
	if b.Default == nil {
		return "-"
	}
	return b.Default.Name()
}

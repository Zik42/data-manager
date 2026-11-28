package vault

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	cfg "github.com/Zik42/data-manager/internal/config"
)

// ErrNoVault means no usable vault is configured. Other errors point at a
// broken config or an unreadable vault and should not be swallowed.
var ErrNoVault = errors.New("no vaults configured")

// ConfigPath returns the user config path used by data-manager.
func ConfigPath() (string, error) {
	return cfg.FilePath()
}

// OpenAll opens every registered vault. DATA_VAULT and DATA_VAULTS override
// the config exactly like the CLI does. Unusable vaults are reported, and the
// remaining vaults are returned when at least one opens.
func OpenAll() ([]*Vault, error) {
	c, err := cfg.Load()
	if err != nil {
		return nil, err
	}
	var refs []string
	switch {
	case strings.TrimSpace(os.Getenv("DATA_VAULT")) != "":
		refs = []string{os.Getenv("DATA_VAULT")}
	case strings.TrimSpace(os.Getenv("DATA_VAULTS")) != "":
		refs = filepath.SplitList(os.Getenv("DATA_VAULTS"))
	default:
		refs = append(refs, c.Vaults...)
	}

	var vaults []*Vault
	var errs []string
	seen := make(map[string]bool)
	for _, ref := range refs {
		if strings.TrimSpace(ref) == "" {
			continue
		}
		p, err := cfg.Canonical(ref)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", ref, err))
			continue
		}
		if seen[p] {
			continue
		}
		seen[p] = true
		v, err := Open(p)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", p, err))
			continue
		}
		vaults = append(vaults, v)
	}
	if len(vaults) == 0 {
		if len(errs) > 0 {
			return nil, fmt.Errorf("no usable vaults: %s", strings.Join(errs, "; "))
		}
		return nil, fmt.Errorf("%w; run `data init` or `data vault add <path>`", ErrNoVault)
	}
	return vaults, nil
}

// OpenDefault opens the default vault, or the first usable vault when no
// default is configured.
func OpenDefault() (*Vault, error) {
	c, err := cfg.Load()
	if err != nil {
		return nil, err
	}
	vaults, err := OpenAll()
	if err != nil {
		return nil, err
	}
	ref := strings.TrimSpace(os.Getenv("DATA_VAULT"))
	if ref == "" {
		ref = strings.TrimSpace(c.DefaultVault)
	}
	if ref == "" {
		return vaults[0], nil
	}
	want, err := cfg.Canonical(ref)
	if err == nil {
		for _, v := range vaults {
			if v.Path == want {
				return v, nil
			}
		}
	}
	for _, v := range vaults {
		if v.Name() == ref || v.Config.ID == ref {
			return v, nil
		}
	}
	return vaults[0], nil
}

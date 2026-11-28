package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const Version = 1

// Config is the user-level registry of vaults.
type Config struct {
	Version      int      `json:"version"`
	DefaultVault string   `json:"default_vault,omitempty"`
	Vaults       []string `json:"vaults,omitempty"`
}

// FilePath returns the location of the user config file.
func FilePath() (string, error) {
	if p := os.Getenv("DATA_CONFIG"); p != "" {
		return ExpandPath(p)
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("find config directory: %w", err)
	}
	return filepath.Join(dir, "data-manager", "config.json"), nil
}

// CacheDir returns the root directory for disposable presentation files.
func CacheDir() (string, error) {
	if p := os.Getenv("DATA_CACHE"); p != "" {
		return ExpandPath(p)
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("find cache directory: %w", err)
	}
	return filepath.Join(dir, "data-manager"), nil
}

// DefaultVaultPath is used by "data init" when no path is given.
func DefaultVaultPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "vault"), nil
}

// Load reads the user config. A missing file is not an error.
func Load() (*Config, error) {
	p, err := FilePath()
	if err != nil {
		return nil, err
	}
	return LoadFrom(p)
}

func LoadFrom(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return &Config{Version: Version}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	if c.Version == 0 {
		c.Version = Version
	}
	if c.Version != Version {
		return nil, fmt.Errorf("unsupported config version %d in %s", c.Version, path)
	}
	return &c, nil
}

func (c *Config) Save() error {
	p, err := FilePath()
	if err != nil {
		return err
	}
	return c.SaveTo(p)
}

func (c *Config) SaveTo(path string) error {
	if c.Version == 0 {
		c.Version = Version
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	return WriteFileAtomic(path, b, 0o600)
}

// AddVault registers path once. It returns true if the vault was added.
func (c *Config) AddVault(path string) (bool, error) {
	p, err := Canonical(path)
	if err != nil {
		return false, err
	}
	for _, existing := range c.Vaults {
		if samePath(existing, p) {
			if c.DefaultVault == "" {
				c.DefaultVault = existing
			}
			return false, nil
		}
	}
	c.Vaults = append(c.Vaults, p)
	if c.DefaultVault == "" {
		c.DefaultVault = p
	}
	return true, nil
}

// RemoveVault unregisters path and returns the removed entry.
func (c *Config) RemoveVault(path string) (string, bool, error) {
	p, err := Canonical(path)
	if err != nil {
		return "", false, err
	}
	for i, existing := range c.Vaults {
		if samePath(existing, p) {
			removed := existing
			c.Vaults = append(c.Vaults[:i], c.Vaults[i+1:]...)
			if samePath(c.DefaultVault, removed) {
				c.DefaultVault = ""
				if len(c.Vaults) > 0 {
					c.DefaultVault = c.Vaults[0]
				}
			}
			return removed, true, nil
		}
	}
	return "", false, nil
}

func (c *Config) SetDefault(path string) error {
	p, err := Canonical(path)
	if err != nil {
		return err
	}
	for _, existing := range c.Vaults {
		if samePath(existing, p) {
			c.DefaultVault = existing
			return nil
		}
	}
	return fmt.Errorf("vault %s is not registered", p)
}

func (c *Config) HasVault(path string) bool {
	p, err := Canonical(path)
	if err != nil {
		return false
	}
	for _, existing := range c.Vaults {
		if samePath(existing, p) {
			return true
		}
	}
	return false
}

func (c *Config) FindByPathOrName(ref string) (string, bool) {
	p, err := Canonical(ref)
	if err == nil {
		for _, existing := range c.Vaults {
			if samePath(existing, p) {
				return existing, true
			}
		}
	}
	// Fall back to a basename match, useful for "data vault use main".
	base := filepath.Base(filepath.Clean(ref))
	var found string
	for _, existing := range c.Vaults {
		if filepath.Base(existing) == base || filepath.Base(filepath.Dir(existing)) == base {
			if found != "" && !samePath(found, existing) {
				return "", false
			}
			found = existing
		}
	}
	return found, found != ""
}

// Canonical expands ~, makes the path absolute and resolves symlinks when
// the path already exists. It does not require the path to exist.
func Canonical(path string) (string, error) {
	p, err := ExpandPath(path)
	if err != nil {
		return "", err
	}
	p, err = filepath.Abs(p)
	if err != nil {
		return "", err
	}
	p = filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		p = resolved
	}
	return p, nil
}

func ExpandPath(path string) (string, error) {
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		if path == "~" {
			return home, nil
		}
		return filepath.Join(home, path[2:]), nil
	}
	return path, nil
}

func samePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	aa, err1 := Canonical(a)
	bb, err2 := Canonical(b)
	if err1 == nil && err2 == nil {
		return aa == bb
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

// WriteFileAtomic writes data to a temporary file in the same directory and
// renames it into place.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(perm); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

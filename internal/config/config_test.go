package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRoundTripAndVaultRegistry(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DATA_CONFIG", filepath.Join(dir, "config.json"))
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Vaults) != 0 {
		t.Fatalf("unexpected vaults: %v", c.Vaults)
	}
	v1 := filepath.Join(dir, "v1")
	v2 := filepath.Join(dir, "v2")
	if err := os.MkdirAll(v1, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(v2, 0o700); err != nil {
		t.Fatal(err)
	}
	added, err := c.AddVault(v1)
	if err != nil || !added {
		t.Fatalf("add v1: %v %v", added, err)
	}
	if added, err := c.AddVault(v1); err != nil || added {
		t.Fatalf("duplicate add: %v %v", added, err)
	}
	if _, err := c.AddVault(v2); err != nil {
		t.Fatal(err)
	}
	if c.DefaultVault != v1 {
		t.Fatalf("default = %s, want %s", c.DefaultVault, v1)
	}
	if err := c.SetDefault(v2); err != nil {
		t.Fatal(err)
	}
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.DefaultVault != v2 || len(loaded.Vaults) != 2 {
		t.Fatalf("loaded = %+v", loaded)
	}
	removed, ok, err := loaded.RemoveVault(v2)
	if err != nil || !ok || removed != v2 {
		t.Fatalf("remove v2: %q %v %v", removed, ok, err)
	}
	if loaded.DefaultVault != v1 {
		t.Fatalf("default after remove = %s", loaded.DefaultVault)
	}
}

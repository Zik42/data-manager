package opener

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Zik42/data-manager/internal/vault"
)

func TestViewPath(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("DATA_CACHE", cache)
	data := filepath.Join(t.TempDir(), "blob")
	if err := os.WriteFile(data, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	e := &vault.Entry{ID: "01a21fb3-00b8-7e8c-ab9c-d1dc76e40718", Kind: vault.KindFile, Name: "report.pdf"}
	pretty, err := ViewPath(e, data, false)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(pretty) != "report.pdf" {
		t.Fatalf("pretty path = %s", pretty)
	}
	raw, err := ViewPath(e, data, true)
	if err != nil {
		t.Fatal(err)
	}
	if raw != data {
		t.Fatalf("raw path = %s, want %s", raw, data)
	}
}

func TestReadYaziChooser(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chooser")
	if err := os.WriteFile(path, []byte("/tmp/a\n/tmp/b\n\n/tmp/a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadYaziChooser(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "/tmp/a" || got[1] != "/tmp/b" {
		t.Fatalf("chooser = %v", got)
	}
}

func TestViewLinkCarriesOriginalName(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("DATA_CACHE", cache)
	data := filepath.Join(t.TempDir(), "blob")
	if err := os.WriteFile(data, []byte("pdf bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	e := &vault.Entry{ID: "01a21fb3-00b8-7e8c-ab9c-d1dc76e40718", Kind: vault.KindFile, Name: "report.pdf"}

	link, err := ViewLink(e, data)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(link) != "report.pdf" {
		t.Fatalf("link name = %s", link)
	}
	target, err := os.Readlink(link)
	if err != nil {
		t.Fatal(err)
	}
	if target != data {
		t.Fatalf("target = %s, want %s", target, data)
	}

	e.Name = "renamed.txt"
	renamed, err := ViewLink(e, data)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(renamed) != "renamed.txt" {
		t.Fatalf("renamed link = %s", renamed)
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Fatalf("old link still exists: %v", err)
	}

	dir := &vault.Entry{ID: e.ID, Kind: vault.KindDir, Name: "project"}
	dirPath := filepath.Join(t.TempDir(), "dirblob")
	if err := os.Mkdir(dirPath, 0o700); err != nil {
		t.Fatal(err)
	}
	got, err := ViewLink(dir, dirPath)
	if err != nil {
		t.Fatal(err)
	}
	if got != dirPath {
		t.Fatalf("directory link = %s, want %s", got, dirPath)
	}
}

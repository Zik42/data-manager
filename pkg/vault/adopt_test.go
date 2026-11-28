package vault

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAdoptDirectoryAndUnadopt(t *testing.T) {
	v := initTestVault(t)
	root := t.TempDir()
	src := filepath.Join(root, "journal")
	writeFile(t, filepath.Join(src, "2026-11-15.note"), "hello", 0o644)
	writeFile(t, filepath.Join(src, ".archive", "old.note"), "old", 0o600)

	res, err := v.AdoptPath(src, AdoptOptions{Name: "journal", Tags: []string{"app:journal"}, Note: "app slot"})
	if err != nil {
		t.Fatal(err)
	}
	e := res.Entry
	if e.Kind != KindDir || e.Name != "journal" || e.FileCount != 2 || e.Size != int64(len("hello")+len("old")) {
		t.Fatalf("entry = %+v", e)
	}
	if e.Mode != 0o755 {
		t.Fatalf("mode = %o", e.Mode)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatalf("source still exists: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(v.ContentPath(e), "2026-11-15.note")); err != nil || string(data) != "hello" {
		t.Fatalf("content = %q, %v", data, err)
	}
	reloaded, err := v.LoadEntry(e.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.Tags) != 1 || reloaded.Tags[0] != "app:journal" || reloaded.Note != "app slot" {
		t.Fatalf("sidecar = %+v", reloaded)
	}

	dest := filepath.Join(root, "restored", "journal")
	un, err := v.Unadopt(e.ID, dest)
	if err != nil {
		t.Fatal(err)
	}
	if un.Destination != dest || len(un.Warnings) != 0 {
		t.Fatalf("unadopt = %+v", un)
	}
	if data, err := os.ReadFile(filepath.Join(dest, "2026-11-15.note")); err != nil || string(data) != "hello" {
		t.Fatalf("restored content = %q, %v", data, err)
	}
	if _, err := os.Stat(v.BlobPath(e.ID)); !os.IsNotExist(err) {
		t.Fatalf("blob still exists: %v", err)
	}
	if _, err := os.Stat(v.EntryPath(e.ID)); !os.IsNotExist(err) {
		t.Fatalf("sidecar still exists: %v", err)
	}
}

func TestAdoptFile(t *testing.T) {
	v := initTestVault(t)
	root := t.TempDir()
	src := filepath.Join(root, "photo.jpg")
	writeFile(t, src, "jpeg-bytes", 0o640)

	res, err := v.AdoptPath(src, AdoptOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Entry.Kind != KindFile || res.Entry.Name != "photo.jpg" || res.Entry.Ext != ".jpg" || res.Entry.Size != int64(len("jpeg-bytes")) {
		t.Fatalf("entry = %+v", res.Entry)
	}
	dest := filepath.Join(root, "out", "copy.jpg")
	if _, err := v.Unadopt(res.Entry.ID, dest); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(dest); err != nil || string(data) != "jpeg-bytes" {
		t.Fatalf("restored = %q, %v", data, err)
	}
}

func TestAdoptRefusesInsideVault(t *testing.T) {
	v := initTestVault(t)
	src := filepath.Join(v.Path, "unmanaged")
	writeFile(t, src, "x", 0o644)
	if _, err := v.AdoptPath(src, AdoptOptions{}); err == nil {
		t.Fatal("expected inside-vault adopt to fail")
	}
}

func TestAdoptRefusesSymlink(t *testing.T) {
	v := initTestVault(t)
	root := t.TempDir()
	target := filepath.Join(root, "target.txt")
	writeFile(t, target, "x", 0o644)
	link := filepath.Join(root, "link.txt")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := v.AdoptPath(link, AdoptOptions{}); err == nil {
		t.Fatal("expected symlink adopt to fail")
	}
}

func TestUnadoptRefusesExistingDestination(t *testing.T) {
	v := initTestVault(t)
	res, err := v.NewEmpty(KindDir, "app", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "app")
	writeFile(t, dest, "x", 0o644)
	if _, err := v.Unadopt(res.Entry.ID, dest); err == nil {
		t.Fatal("expected existing destination to fail")
	}
}

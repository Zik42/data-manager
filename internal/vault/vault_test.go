package vault

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func initTestVault(t *testing.T) *Vault {
	t.Helper()
	v, _, err := Init(filepath.Join(t.TempDir(), "vault"), "test")
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func writeFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func TestNewEmptyFileNamedAfterID(t *testing.T) {
	v := initTestVault(t)
	res, err := v.NewEmpty(KindFile, "", []string{"empty"}, "note")
	if err != nil {
		t.Fatal(err)
	}
	e := res.Entry
	if e.Name != e.ID || e.Kind != KindFile || e.Size != 0 {
		t.Fatalf("unexpected entry: %+v", e)
	}
	content := v.ContentPath(e)
	if info, err := os.Stat(content); err != nil || info.Size() != 0 || !info.Mode().IsRegular() {
		t.Fatalf("content: %+v %v", info, err)
	}
	if got, err := v.LoadEntry(e.ID); err != nil || got.Name != e.ID {
		t.Fatalf("reload: %+v %v", got, err)
	}
	doctor, err := Doctor([]*Vault{v}, DoctorOptions{})
	if err != nil || doctor.Errors != 0 {
		t.Fatalf("doctor: %+v %v", doctor, err)
	}
}

func TestNewEmptyWithName(t *testing.T) {
	v := initTestVault(t)
	file, err := v.NewEmpty(KindFile, "notes.txt", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if file.Entry.Name != "notes.txt" || file.Entry.Ext != ".txt" {
		t.Fatalf("file entry = %+v", file.Entry)
	}
	dir, err := v.NewEmpty(KindDir, "project", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if dir.Entry.Name != "project" || dir.Entry.Kind != KindDir {
		t.Fatalf("dir entry = %+v", dir.Entry)
	}
	if _, err := v.NewEmpty(KindFile, "../bad", nil, ""); err == nil {
		t.Fatal("expected invalid name to fail")
	}
}

func TestFileImportGetExportTrash(t *testing.T) {
	v := initTestVault(t)
	src := filepath.Join(t.TempDir(), "hello.txt")
	writeFile(t, src, "hello world\n", 0o640)

	res, err := v.ImportPath(src, ImportOptions{Tags: []string{"demo"}})
	if err != nil {
		t.Fatal(err)
	}
	e := res.Entry
	if e.Kind != KindFile || e.Name != "hello.txt" || e.Size != 12 {
		t.Fatalf("unexpected entry: %+v", e)
	}
	content := v.ContentPath(e)
	if info, err := os.Stat(content); err != nil || info.Mode().Perm() != 0o640 {
		t.Fatalf("content mode: %+v %v", info, err)
	}
	if got, err := os.ReadFile(content); err != nil || string(got) != "hello world\n" {
		t.Fatalf("content = %q %v", got, err)
	}

	destDir := t.TempDir()
	out, err := v.Export(e, destDir, false)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(out) != "hello.txt" {
		t.Fatalf("exported = %s", out)
	}

	if err := v.Remove(e, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(v.BlobPath(e.ID)); !os.IsNotExist(err) {
		t.Fatalf("wrapper still exists: %v", err)
	}
	trashed, err := v.LoadTrashEntry(e.ID)
	if err != nil || trashed.Name != "hello.txt" {
		t.Fatalf("trash entry: %+v %v", trashed, err)
	}
	if _, err := v.Restore(e.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(v.ContentPath(e)); err != nil {
		t.Fatalf("restored content: %v", err)
	}
}

func TestDirectoryImportRenameAndInPlaceEdit(t *testing.T) {
	v := initTestVault(t)
	src := filepath.Join(t.TempDir(), "project")
	writeFile(t, filepath.Join(src, "go.mod"), "module demo\n", 0o644)
	writeFile(t, filepath.Join(src, "cmd", "main.go"), "package main\n", 0o644)
	if err := os.MkdirAll(filepath.Join(src, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	res, err := v.ImportPath(src, ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	e := res.Entry
	if e.Kind != KindDir || e.Name != "project" || e.FileCount != 2 {
		t.Fatalf("unexpected entry: %+v", e)
	}
	content := v.ContentPath(e)
	if got, err := os.ReadFile(filepath.Join(content, "cmd", "main.go")); err != nil || string(got) != "package main\n" {
		t.Fatalf("content = %q %v", got, err)
	}

	if err := v.Rename(e, "renamed-project"); err != nil {
		t.Fatal(err)
	}
	if e.Name != "renamed-project" {
		t.Fatalf("name = %s", e.Name)
	}
	if _, err := os.Stat(filepath.Join(v.BlobPath(e.ID), "project")); !os.IsNotExist(err) {
		t.Fatal("old root entry still exists")
	}
	reloaded, err := v.LoadEntry(e.ID)
	if err != nil || reloaded.Name != "renamed-project" {
		t.Fatalf("reloaded: %+v %v", reloaded, err)
	}

	writeFile(t, filepath.Join(v.ContentPath(reloaded), "new.txt"), "new", 0o644)
	after, err := v.LoadEntry(e.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.FileCount != 3 || after.Size <= reloaded.Size {
		t.Fatalf("in-place edit not reflected: before=%+v after=%+v", reloaded, after)
	}
	doctor, err := Doctor([]*Vault{v}, DoctorOptions{})
	if err != nil || doctor.Errors != 0 {
		t.Fatalf("doctor: %+v %v", doctor, err)
	}
}

func TestDoctorStructureAndOrphanSidecar(t *testing.T) {
	v := initTestVault(t)
	src := filepath.Join(t.TempDir(), "a.txt")
	writeFile(t, src, "a", 0o644)
	res, err := v.ImportPath(src, ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	e := res.Entry

	writeFile(t, filepath.Join(v.BlobPath(e.ID), "extra"), "x", 0o600)
	doctor, err := Doctor([]*Vault{v}, DoctorOptions{})
	if err != nil || doctor.Errors == 0 {
		t.Fatalf("extra wrapper entry not detected: %+v %v", doctor, err)
	}
	if err := os.Remove(filepath.Join(v.BlobPath(e.ID), "extra")); err != nil {
		t.Fatal(err)
	}

	orphanID, err := NewID()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(v.EntryPath(orphanID), []byte(`{"version":2,"id":"`+orphanID+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	doctor, err = Doctor([]*Vault{v}, DoctorOptions{})
	if err != nil || doctor.Errors == 0 {
		t.Fatalf("orphan sidecar not detected: %+v %v", doctor, err)
	}
	doctor, err = Doctor([]*Vault{v}, DoctorOptions{Fix: true})
	if err != nil || doctor.Fixed == 0 {
		t.Fatalf("fix: %+v %v", doctor, err)
	}
	if _, err := os.Stat(v.EntryPath(orphanID)); !os.IsNotExist(err) {
		t.Fatalf("orphan sidecar still exists: %v", err)
	}
}

func TestImportRejectsVaultInsideSource(t *testing.T) {
	v := initTestVault(t)
	if _, err := v.ImportPath(filepath.Dir(v.Path), ImportOptions{}); err == nil {
		t.Fatal("expected import of directory containing the vault to fail")
	}
}

func TestMergeCopiesAndUnionsTags(t *testing.T) {
	a := initTestVault(t)
	b := initTestVault(t)
	src := filepath.Join(t.TempDir(), "data.txt")
	writeFile(t, src, "one", 0o644)
	res, err := a.ImportPath(src, ImportOptions{Tags: []string{"a"}})
	if err != nil {
		t.Fatal(err)
	}
	merged, err := Merge(b, []*Vault{a}, MergeOptions{})
	if err != nil || merged.Copied != 1 || len(merged.Conflicts) != 0 {
		t.Fatalf("merge = %+v %v", merged, err)
	}
	e, err := b.LoadEntry(res.Entry.ID)
	if err != nil || e.Name != "data.txt" {
		t.Fatalf("target entry: %+v %v", e, err)
	}
	if got, err := os.ReadFile(b.ContentPath(e)); err != nil || string(got) != "one" {
		t.Fatalf("target content = %q %v", got, err)
	}
	res2, err := a.ImportPath(src, ImportOptions{Tags: []string{"b"}})
	if err != nil {
		t.Fatal(err)
	}
	if res2.Entry.ID == res.Entry.ID {
		t.Fatal("expected a new id for a second import")
	}
}

func TestMigrateV1(t *testing.T) {
	root := t.TempDir()
	vaultPath := filepath.Join(root, "v1")
	meta := filepath.Join(vaultPath, ".meta")
	for _, dir := range []string{filepath.Join(meta, "entries"), filepath.Join(meta, "trees"), filepath.Join(meta, "trash"), filepath.Join(meta, "tmp")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	vaultID, _ := NewID()
	fileID, _ := NewID()
	dirID, _ := NewID()
	cfgData := map[string]any{"version": 1, "id": vaultID, "name": "v1", "created_at": time.Now().UTC()}
	b, _ := json.Marshal(cfgData)
	if err := os.WriteFile(filepath.Join(meta, "config.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(vaultPath, fileID), "v1 file", 0o644)
	writeFile(t, filepath.Join(vaultPath, dirID, "x.txt"), "x", 0o644)
	writeLegacyEntry(t, filepath.Join(meta, "entries", fileID+".json"), legacyEntry{
		Version: 1, ID: fileID, Kind: KindFile, Name: "old.txt", ImportedAt: time.Now().UTC(), Tags: []string{"old"},
	})
	writeLegacyEntry(t, filepath.Join(meta, "entries", dirID+".json"), legacyEntry{
		Version: 1, ID: dirID, Kind: KindDir, Name: "old-dir", ImportedAt: time.Now().UTC(),
	})

	rep, err := MigrateVault(vaultPath, true)
	if err != nil || rep.Blobs != 2 {
		t.Fatalf("dry run: %+v %v", rep, err)
	}
	if _, err := os.Stat(filepath.Join(vaultPath, fileID)); err != nil {
		t.Fatal("dry run changed file blob")
	}
	rep, err = MigrateVault(vaultPath, false)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Backup == "" {
		t.Fatal("expected metadata backup")
	}
	v, err := Open(vaultPath)
	if err != nil {
		t.Fatal(err)
	}
	f, err := v.LoadEntry(fileID)
	if err != nil || f.Name != "old.txt" || f.Kind != KindFile {
		t.Fatalf("migrated file: %+v %v", f, err)
	}
	if got, err := os.ReadFile(v.ContentPath(f)); err != nil || string(got) != "v1 file" {
		t.Fatalf("migrated file content = %q %v", got, err)
	}
	d, err := v.LoadEntry(dirID)
	if err != nil || d.Name != "old-dir" || d.Kind != KindDir {
		t.Fatalf("migrated dir: %+v %v", d, err)
	}
	if _, err := os.Stat(filepath.Join(v.ContentPath(d), "x.txt")); err != nil {
		t.Fatal(err)
	}
	doctor, err := Doctor([]*Vault{v}, DoctorOptions{})
	if err != nil || doctor.Errors != 0 {
		t.Fatalf("doctor after migration: %+v %v", doctor, err)
	}
}

func writeLegacyEntry(t *testing.T, path string, e legacyEntry) {
	t.Helper()
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

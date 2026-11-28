package vault

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	if e.Name != e.ID {
		t.Fatalf("name = %q, id = %q", e.Name, e.ID)
	}
	if e.Kind != KindFile || e.Size != 0 || e.FileCount != 0 {
		t.Fatalf("unexpected entry: %+v", e)
	}
	sum := sha256.Sum256(nil)
	if e.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("empty file hash = %s", e.SHA256)
	}
	if len(e.Tags) != 1 || e.Tags[0] != "empty" || e.Note != "note" {
		t.Fatalf("metadata not stored: %+v", e)
	}
	info, err := os.Stat(v.DataPath(e.ID))
	if err != nil || info.Size() != 0 || !info.Mode().IsRegular() {
		t.Fatalf("empty data file: %+v %v", info, err)
	}
	doctor, err := Doctor([]*Vault{v}, DoctorOptions{Deep: true})
	if err != nil || doctor.Errors != 0 {
		t.Fatalf("doctor: %+v %v", doctor, err)
	}
	outDir := t.TempDir()
	target, err := v.Export(e, outDir, false)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(target) != e.ID {
		t.Fatalf("exported name = %q, want %q", target, e.ID)
	}
}

func TestNewEmptyWithName(t *testing.T) {
	v := initTestVault(t)
	file, err := v.NewEmpty(KindFile, "notes.txt", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	e := file.Entry
	if e.Name != "notes.txt" || e.Ext != ".txt" {
		t.Fatalf("file entry = %+v", e)
	}
	outDir := t.TempDir()
	target, err := v.Export(e, outDir, false)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(target) != "notes.txt" {
		t.Fatalf("exported = %s", target)
	}

	dir, err := v.NewEmpty(KindDir, "project", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if dir.Entry.Name != "project" || dir.Entry.Ext != "" {
		t.Fatalf("dir entry = %+v", dir.Entry)
	}
	if _, err := v.NewEmpty(KindFile, "../bad", nil, ""); err == nil {
		t.Fatal("expected invalid name to fail")
	}
}

func TestNewEmptyDirectoryNamedAfterID(t *testing.T) {
	v := initTestVault(t)
	res, err := v.NewEmpty(KindDir, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	e := res.Entry
	if e.Name != e.ID {
		t.Fatalf("name = %q, id = %q", e.Name, e.ID)
	}
	if e.Kind != KindDir || e.Size != 0 || e.FileCount != 0 {
		t.Fatalf("unexpected entry: %+v", e)
	}
	info, err := os.Stat(v.DataPath(e.ID))
	if err != nil || !info.IsDir() {
		t.Fatalf("empty data directory: %+v %v", info, err)
	}
	items, err := os.ReadDir(v.DataPath(e.ID))
	if err != nil || len(items) != 0 {
		t.Fatalf("directory is not empty: %v %v", items, err)
	}
	tree, err := v.LoadTree(e.ID)
	if err != nil || len(tree.Entries) != 0 {
		t.Fatalf("empty tree: %+v %v", tree, err)
	}
	doctor, err := Doctor([]*Vault{v}, DoctorOptions{Deep: true})
	if err != nil || doctor.Errors != 0 {
		t.Fatalf("doctor: %+v %v", doctor, err)
	}
	outDir := t.TempDir()
	target, err := v.Export(e, outDir, false)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(target) != e.ID {
		t.Fatalf("exported name = %q, want %q", target, e.ID)
	}
	items, err = os.ReadDir(target)
	if err != nil || len(items) != 0 {
		t.Fatalf("exported directory is not empty: %v %v", items, err)
	}
}

func TestNewEmptyRejectsUnknownKind(t *testing.T) {
	v := initTestVault(t)
	if _, err := v.NewEmpty(Kind("other"), "", nil, ""); err == nil {
		t.Fatal("expected an error for an unknown kind")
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
	if e.Kind != KindFile || e.Size != 12 {
		t.Fatalf("unexpected entry: %+v", e)
	}
	if e.Tags[0] != "demo" {
		t.Fatalf("tags not stored: %+v", e.Tags)
	}
	data := v.DataPath(e.ID)
	if _, err := os.Stat(data); err != nil {
		t.Fatal(err)
	}
	sum, err := HashFile(data)
	if err != nil || sum != e.SHA256 {
		t.Fatalf("hash = %s, %v; want %s", sum, err, e.SHA256)
	}

	destDir := t.TempDir()
	out, err := v.Export(e, destDir, false)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "hello world\n" {
		t.Fatalf("exported content = %q", got)
	}
	info, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 {
		t.Fatalf("exported mode = %04o", info.Mode().Perm())
	}

	if err := v.Remove(e, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(data); !os.IsNotExist(err) {
		t.Fatalf("data still exists after soft delete: %v", err)
	}
	if _, err := v.LoadTrashEntry(e.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Restore(e.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(data); err != nil {
		t.Fatalf("data missing after restore: %v", err)
	}
}

func TestDirectoryImportRehashAndDoctor(t *testing.T) {
	v := initTestVault(t)
	src := filepath.Join(t.TempDir(), "project")
	writeFile(t, filepath.Join(src, "go.mod"), "module demo\n", 0o644)
	writeFile(t, filepath.Join(src, "cmd", "main.go"), "package main\n", 0o644)
	writeFile(t, filepath.Join(src, "run.sh"), "#!/bin/sh\n", 0o755)
	if err := os.MkdirAll(filepath.Join(src, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("go.mod", filepath.Join(src, "link")); err != nil {
		t.Logf("symlink not supported: %v", err)
	}

	res, err := v.ImportPath(src, ImportOptions{Tags: []string{"project"}})
	if err != nil {
		t.Fatal(err)
	}
	e := res.Entry
	if e.Kind != KindDir || e.FileCount != 3 {
		t.Fatalf("unexpected entry: %+v", e)
	}
	blob := v.DataPath(e.ID)
	if info, err := os.Stat(blob); err != nil || !info.IsDir() {
		t.Fatalf("directory blob missing: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(blob, "cmd", "main.go")); err != nil || string(got) != "package main\n" {
		t.Fatalf("copied content = %q, %v", got, err)
	}
	if info, err := os.Stat(filepath.Join(blob, "run.sh")); err != nil || info.Mode().Perm() != 0o755 {
		t.Fatalf("mode not preserved: %v %v", info, err)
	}

	doctor, err := Doctor([]*Vault{v}, DoctorOptions{Deep: true})
	if err != nil {
		t.Fatal(err)
	}
	if doctor.Errors != 0 {
		t.Fatalf("doctor reported errors: %+v", doctor.Issues)
	}

	oldHash := e.TreeSHA256
	writeFile(t, filepath.Join(blob, "extra.txt"), "extra", 0o644)
	doctor, err = Doctor([]*Vault{v}, DoctorOptions{Deep: true})
	if err != nil {
		t.Fatal(err)
	}
	if doctor.Errors == 0 {
		t.Fatal("doctor did not detect modified directory")
	}
	if err := v.Rehash(e); err != nil {
		t.Fatal(err)
	}
	if e.TreeSHA256 == oldHash {
		t.Fatal("tree hash did not change after rehash")
	}
	doctor, err = Doctor([]*Vault{v}, DoctorOptions{Deep: true})
	if err != nil {
		t.Fatal(err)
	}
	if doctor.Errors != 0 {
		t.Fatalf("doctor after rehash: %+v", doctor.Issues)
	}

	outDir := t.TempDir()
	out, err := v.Export(e, outDir, false)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(out, "extra.txt")); err != nil || string(got) != "extra" {
		t.Fatalf("exported dir content = %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(out, "empty")); err != nil {
		t.Fatalf("empty dir not exported: %v", err)
	}
}

func TestDoctorDetectsAndFixesOrphan(t *testing.T) {
	v := initTestVault(t)
	id, err := NewID()
	if err != nil {
		t.Fatal(err)
	}
	orphan := filepath.Join(v.Path, id)
	if err := os.WriteFile(orphan, []byte("orphan"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := Doctor([]*Vault{v}, DoctorOptions{Deep: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Errors != 1 {
		t.Fatalf("errors = %d, want 1: %+v", res.Errors, res.Issues)
	}
	res, err = Doctor([]*Vault{v}, DoctorOptions{Deep: true, Fix: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Fixed == 0 {
		t.Fatalf("nothing fixed: %+v", res)
	}
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Fatalf("orphan still exists: %v", err)
	}
	res, err = Doctor([]*Vault{v}, DoctorOptions{Deep: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Errors != 0 {
		t.Fatalf("doctor after fix: %+v", res.Issues)
	}
}

func TestImportRejectsVaultInsideSource(t *testing.T) {
	v := initTestVault(t)
	if _, err := v.ImportPath(filepath.Dir(v.Path), ImportOptions{}); err == nil {
		t.Fatal("expected import of directory containing the vault to fail")
	}
}

func TestImportDedupe(t *testing.T) {
	v := initTestVault(t)
	src := filepath.Join(t.TempDir(), "same.txt")
	writeFile(t, src, "same", 0o644)
	first, err := v.ImportPath(src, ImportOptions{Tags: []string{"one"}})
	if err != nil {
		t.Fatal(err)
	}
	second, err := v.ImportPath(src, ImportOptions{Tags: []string{"two"}, Dedupe: true, SearchVaults: []*Vault{v}})
	if err != nil {
		t.Fatal(err)
	}
	if !second.Deduped || second.Entry.ID != first.Entry.ID {
		t.Fatalf("expected dedupe to reuse %s, got %+v", first.Entry.ID, second)
	}
	e, err := v.LoadEntry(first.Entry.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(e.Tags) != 2 {
		t.Fatalf("tags not merged: %+v", e.Tags)
	}
}

func TestMergeCopiesAndDetectsConflict(t *testing.T) {
	a := initTestVault(t)
	b := initTestVault(t)
	src := filepath.Join(t.TempDir(), "data.txt")
	writeFile(t, src, "one", 0o644)
	res, err := a.ImportPath(src, ImportOptions{Tags: []string{"a"}})
	if err != nil {
		t.Fatal(err)
	}
	merged, err := Merge(b, []*Vault{a}, MergeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if merged.Copied != 1 || len(merged.Conflicts) != 0 {
		t.Fatalf("merge = %+v", merged)
	}
	e, err := b.LoadEntry(res.Entry.ID)
	if err != nil {
		t.Fatal(err)
	}
	if e.SHA256 != res.Entry.SHA256 {
		t.Fatal("merged entry differs")
	}

	// Same UUID, different content must be a conflict. Update the metadata too:
	// a stale hash is a doctor problem, not a legitimate second version.
	writeFile(t, b.DataPath(e.ID), "two", 0o644)
	e.Size = 3
	e.SHA256, err = HashFile(b.DataPath(e.ID))
	if err != nil {
		t.Fatal(err)
	}
	if err := b.SaveEntry(e); err != nil {
		t.Fatal(err)
	}
	merged, err = Merge(b, []*Vault{a}, MergeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(merged.Conflicts) != 1 {
		t.Fatalf("expected one conflict, got %+v", merged)
	}
}

func TestTreeHashStableAcrossCopy(t *testing.T) {
	src := filepath.Join(t.TempDir(), "tree")
	writeFile(t, filepath.Join(src, "a", "b.txt"), "b", 0o644)
	writeFile(t, filepath.Join(src, "z.txt"), "z", 0o600)
	dst := filepath.Join(t.TempDir(), "copy")
	built, err := BuildTree(src, dst)
	if err != nil {
		t.Fatal(err)
	}
	scanned, err := ScanTree(dst, true)
	if err != nil {
		t.Fatal(err)
	}
	if built.Hash() != scanned.Hash() {
		t.Fatalf("hash mismatch: %s != %s", built.Hash(), scanned.Hash())
	}
	if problems := CompareTrees(built, scanned, true); len(problems) != 0 {
		t.Fatalf("unexpected differences: %v", problems)
	}
	found := false
	for _, entry := range built.Entries {
		if strings.HasSuffix(entry.Path, "b.txt") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("nested file not in manifest: %+v", built.Entries)
	}
}

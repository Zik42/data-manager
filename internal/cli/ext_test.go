package cli

import (
	"reflect"
	"testing"

	"github.com/Zik42/data-manager/internal/vault"
)

func TestNormalizeExts(t *testing.T) {
	got := normalizeExts([]string{"PDF", ".md, txt", "pdf", ""})
	want := []string{".pdf", ".md", ".txt"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("normalizeExts = %v, want %v", got, want)
	}
}

func TestHasAnyExt(t *testing.T) {
	file := &vault.Entry{Kind: vault.KindFile, Ext: ".PDF"}
	if !hasAnyExt(file, normalizeExts([]string{"pdf"})) {
		t.Fatal("expected .pdf to match")
	}
	if hasAnyExt(file, normalizeExts([]string{"md"})) {
		t.Fatal("unexpected .md match")
	}
	dir := &vault.Entry{Kind: vault.KindDir}
	if hasAnyExt(dir, normalizeExts([]string{"pdf"})) {
		t.Fatal("directory must not match an extension")
	}
	archive := &vault.Entry{Kind: vault.KindFile, Name: "backup.tar.gz", Ext: ".gz"}
	if !hasAnyExt(archive, normalizeExts([]string{"tar.gz"})) {
		t.Fatal("compound suffix did not match")
	}
}

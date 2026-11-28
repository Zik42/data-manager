package opener

import (
	"os"
	"path/filepath"
	"testing"
)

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

package tui

import (
	"os"
	"path/filepath"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Zik42/data-manager/internal/vault"
)

func testBackend(t *testing.T) Backend {
	t.Helper()
	v, _, err := vault.Init(filepath.Join(t.TempDir(), "vault"), "test")
	if err != nil {
		t.Fatal(err)
	}
	add := func(name, content string, tags []string) {
		path := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := v.ImportPath(path, vault.ImportOptions{Tags: tags}); err != nil {
			t.Fatal(err)
		}
	}
	add("alpha.txt", "alpha", []string{"one"})
	add("beta.txt", "beta beta", []string{"two"})
	return Backend{Vaults: []*vault.Vault{v}, Default: v}
}

func key(s string) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func TestFilterAndSort(t *testing.T) {
	m := New(testBackend(t), false)
	m.filter = "alpha"
	m.applyView("")
	if len(m.filtered) != 1 || m.filtered[0].Entry.Name != "alpha.txt" {
		t.Fatalf("filtered = %+v", m.filtered)
	}
	m.filter = ""
	m.sort = sortName
	m.applyView("")
	if len(m.filtered) != 2 || m.filtered[0].Entry.Name != "alpha.txt" {
		t.Fatalf("sort = %+v", m.filtered)
	}
	m.sort = sortSize
	m.applyView("")
	if m.filtered[0].Entry.Size < m.filtered[1].Entry.Size {
		t.Fatalf("size sort = %+v", m.filtered)
	}
}

func TestRenameThroughModel(t *testing.T) {
	m := New(testBackend(t), false)
	m.filter = "alpha"
	m.applyView("")
	id := m.selectedID()
	model, _ := m.handleKey(key("r"))
	m = model.(Model)
	if m.mode != modeInput {
		t.Fatalf("mode = %v", m.mode)
	}
	m.input.SetValue("renamed.txt")
	model, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	m = model.(Model)
	if m.mode != modeNormal {
		t.Fatalf("mode after submit = %v", m.mode)
	}
	entry, err := m.backend.Default.LoadEntry(id)
	if err != nil {
		t.Fatal(err)
	}
	if entry.Name != "renamed.txt" {
		t.Fatalf("name = %q", entry.Name)
	}
}

func TestNewEmptyFromModel(t *testing.T) {
	m := New(testBackend(t), false)
	model, _ := m.handleKey(key("n"))
	m = model.(Model)
	if len(m.items) != 3 {
		t.Fatalf("items = %d", len(m.items))
	}
	it, ok := m.selected()
	if !ok || it.Entry.Name != it.Entry.ID || it.Entry.Kind != vault.KindFile {
		t.Fatalf("selected = %+v", it)
	}
}

func TestQuitAndHelp(t *testing.T) {
	m := New(testBackend(t), false)
	model, _ := m.handleKey(key("?"))
	m = model.(Model)
	if m.mode != modeHelp {
		t.Fatalf("mode = %v", m.mode)
	}
	model, _ = m.handleKey(key("x"))
	m = model.(Model)
	if m.mode != modeNormal {
		t.Fatalf("mode after help = %v", m.mode)
	}
	_, cmd := m.handleKey(key("q"))
	if cmd == nil {
		t.Fatal("q returned no command")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatalf("q returned %T", cmd())
	}
}

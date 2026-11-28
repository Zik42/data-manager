package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	cfg "github.com/Zik42/data-manager/internal/config"
	"github.com/Zik42/data-manager/internal/ui"
	"github.com/Zik42/data-manager/internal/vault"
)

type appCtx struct {
	cfg    *cfg.Config
	vaults []*vault.Vault
	def    *vault.Vault
}

type entryView struct {
	*vault.Entry
	Vault     string `json:"vault"`
	VaultName string `json:"vault_name"`
	Path      string `json:"path"`
}

func loadRuntime(requireDefault bool) (*appCtx, error) {
	c, err := cfg.Load()
	if err != nil {
		return nil, err
	}
	rt := &appCtx{cfg: c}

	var refs []string
	switch {
	case os.Getenv("DATA_VAULT") != "":
		refs = []string{os.Getenv("DATA_VAULT")}
	case os.Getenv("DATA_VAULTS") != "":
		refs = filepath.SplitList(os.Getenv("DATA_VAULTS"))
	default:
		refs = append(refs, c.Vaults...)
	}
	seen := make(map[string]bool)
	for _, ref := range refs {
		if strings.TrimSpace(ref) == "" {
			continue
		}
		p, err := cfg.Canonical(ref)
		if err != nil {
			ui.Warnf("skip vault %s: %v", ref, err)
			continue
		}
		if seen[p] {
			continue
		}
		seen[p] = true
		v, err := vault.Open(p)
		if err != nil {
			ui.Warnf("skip vault %s: %v", p, err)
			continue
		}
		rt.vaults = append(rt.vaults, v)
	}
	if len(rt.vaults) == 0 {
		if requireDefault {
			return nil, fmt.Errorf("no usable vaults; run `data init` or `data vault add <path>`")
		}
		return rt, nil
	}

	defaultRef := os.Getenv("DATA_VAULT")
	if defaultRef == "" {
		defaultRef = c.DefaultVault
	}
	if defaultRef == "" {
		rt.def = rt.vaults[0]
	} else {
		for _, v := range rt.vaults {
			if pathEqual(v.Path, defaultRef) || v.Name() == defaultRef || v.Config.ID == defaultRef {
				rt.def = v
				break
			}
		}
		if rt.def == nil {
			rt.def = rt.vaults[0]
		}
	}
	if requireDefault && rt.def == nil {
		return nil, fmt.Errorf("no default vault; run `data vault use <vault>`")
	}
	return rt, nil
}

func (rt *appCtx) findVault(ref string, openIfNeeded bool) (*vault.Vault, error) {
	if ref == "" {
		if rt.def == nil {
			return nil, fmt.Errorf("no default vault")
		}
		return rt.def, nil
	}
	p, err := cfg.Canonical(ref)
	if err == nil {
		for _, v := range rt.vaults {
			if pathEqual(v.Path, p) {
				return v, nil
			}
		}
	}
	for _, v := range rt.vaults {
		if strings.EqualFold(v.Name(), ref) || v.Config.ID == ref || filepath.Base(v.Path) == ref {
			return v, nil
		}
	}
	if openIfNeeded && err == nil {
		v, err := vault.Open(p)
		if err == nil {
			return v, nil
		}
	}
	return nil, fmt.Errorf("vault %q not found", ref)
}

func (rt *appCtx) matchingVaults(ref string) ([]*vault.Vault, error) {
	if ref == "" {
		return rt.vaults, nil
	}
	v, err := rt.findVault(ref, false)
	if err != nil {
		return nil, err
	}
	return []*vault.Vault{v}, nil
}

func (rt *appCtx) resolveOne(prefix, vaultRef string) (vault.Location, error) {
	vs, err := rt.matchingVaults(vaultRef)
	if err != nil {
		return vault.Location{}, err
	}
	locs, err := vault.Resolve(vs, prefix)
	if err != nil {
		return vault.Location{}, err
	}
	if len(locs) == 1 {
		return locs[0], nil
	}
	if rt.def != nil {
		for _, loc := range locs {
			if loc.Vault.Path == rt.def.Path {
				return loc, nil
			}
		}
	}
	return locs[0], nil
}

func (rt *appCtx) allEntries(vaultRef string) ([]entryView, []error) {
	vs, err := rt.matchingVaults(vaultRef)
	if err != nil {
		return nil, []error{err}
	}
	byID := make(map[string]entryView)
	var errs []error
	for _, v := range vs {
		entries, scanErrs := v.ScanEntries()
		errs = append(errs, scanErrs...)
		for _, e := range entries {
			view := entryView{
				Entry:     e,
				Vault:     v.Path,
				VaultName: v.Name(),
				Path:      v.DataPath(e.ID),
			}
			existing, ok := byID[e.ID]
			if !ok {
				byID[e.ID] = view
				continue
			}
			// Prefer the default vault for duplicate copies.
			if rt.def != nil && v.Path == rt.def.Path {
				byID[e.ID] = view
			} else if existing.Vault != "" && rt.def != nil && existing.Vault == rt.def.Path {
				continue
			}
		}
	}
	out := make([]entryView, 0, len(byID))
	for _, view := range byID {
		out = append(out, view)
	}
	return out, errs
}

func (rt *appCtx) nameFor(v *vault.Vault) string {
	if v == nil {
		return ""
	}
	return v.Name()
}

func (rt *appCtx) vaultPaths() []string {
	out := make([]string, 0, len(rt.vaults))
	for _, v := range rt.vaults {
		out = append(out, v.Path)
	}
	return out
}

func pathEqual(a, b string) bool {
	aa, err1 := cfg.Canonical(a)
	bb, err2 := cfg.Canonical(b)
	if err1 != nil || err2 != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return aa == bb
}

func sortEntryViews(views []entryView, key string, reverse bool) {
	less := func(i, j int) bool {
		a, b := views[i], views[j]
		switch key {
		case "name":
			al, bl := strings.ToLower(a.Name), strings.ToLower(b.Name)
			if al != bl {
				return al < bl
			}
			if a.Name != b.Name {
				return a.Name < b.Name
			}
		case "size":
			if a.Size != b.Size {
				return a.Size < b.Size
			}
			return a.ID < b.ID
		case "created":
			if !a.CreatedAt.Equal(b.CreatedAt) {
				return a.CreatedAt.Before(b.CreatedAt)
			}
		case "id":
			return a.ID < b.ID
		default: // imported, newest first is handled by reverse
			if !a.ImportedAt.Equal(b.ImportedAt) {
				return a.ImportedAt.Before(b.ImportedAt)
			}
		}
		return a.ID < b.ID
	}
	sort.SliceStable(views, less)
	if reverse {
		for i, j := 0, len(views)-1; i < j; i, j = i+1, j-1 {
			views[i], views[j] = views[j], views[i]
		}
	}
}

func entryHashValue(e *vault.Entry) string {
	if e.Kind == vault.KindDir {
		return e.TreeSHA256
	}
	return e.SHA256
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.Local().Format("2006-01-02 15:04:05")
}

func formatTags(tags []string) string {
	if len(tags) == 0 {
		return "-"
	}
	return strings.Join(tags, ",")
}

func (rt *appCtx) updateEntry(loc vault.Location, change func(*vault.Entry) bool) (bool, error) {
	lock, err := loc.Vault.Lock()
	if err != nil {
		return false, err
	}
	defer loc.Vault.Unlock(lock)
	e, err := loc.Vault.LoadEntry(loc.Entry.ID)
	if err != nil {
		return false, err
	}
	if !change(e) {
		return false, nil
	}
	if err := loc.Vault.SaveEntry(e); err != nil {
		return false, err
	}
	loc.Entry = e
	return true, nil
}

func scanWarnings(errs []error) {
	if quiet {
		return
	}
	for _, err := range errs {
		ui.Warnf("%v", err)
	}
}

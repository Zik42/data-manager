package cli

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	cfg "github.com/Zik42/data-manager/internal/config"
	"github.com/Zik42/data-manager/internal/opener"
	"github.com/Zik42/data-manager/internal/ui"
	"github.com/Zik42/data-manager/internal/vault"
)

func newDoctorCmd() *cobra.Command {
	var (
		quick bool
		fix   bool
	)
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Validate vault consistency",
		Long:  "Check metadata, blob presence, sizes, hashes and directory manifests. By default contents are hashed; --quick skips hashing.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(false)
			if err != nil {
				return err
			}
			if len(rt.vaults) == 0 {
				return errors.New("no usable vaults; run `data init` or `data vault add <path>`")
			}
			res, err := vault.Doctor(rt.vaults, vault.DoctorOptions{Deep: !quick, Fix: fix})
			if err != nil {
				return err
			}
			if rt.cfg.DefaultVault == "" && len(rt.vaults) > 1 {
				res.Issues = append(res.Issues, vault.Issue{
					Severity: vault.SeverityWarn, Code: "no_default_vault",
					Message: "no default vault is configured",
				})
				res.Warns++
			}
			if jsonOutput {
				if err := ui.JSON(os.Stdout, res); err != nil {
					return err
				}
				return doctorExit(res)
			}
			if len(res.Issues) == 0 {
				ui.Successf("%s checked, no problems found", ui.Plural(res.Vaults, "vault", "vaults"))
			} else {
				rows := make([][]string, 0, len(res.Issues))
				for _, issue := range res.Issues {
					rows = append(rows, []string{
						issue.Severity, issue.Code, issue.Vault, ui.ShortID(issue.ID), issue.Message,
					})
				}
				ui.Table([]string{"SEVERITY", "CODE", "VAULT", "ID", "MESSAGE"}, rows)
			}
			fmt.Fprintf(os.Stderr, "%s checked: %d error(s), %d warning(s)", ui.Plural(res.Vaults, "vault", "vaults"), res.Errors, res.Warns)
			if fix {
				fmt.Fprintf(os.Stderr, ", %d item(s) quarantined/cleaned", res.Fixed)
			}
			fmt.Fprintln(os.Stderr)
			return doctorExit(res)
		},
	}
	cmd.Flags().BoolVar(&quick, "quick", false, "skip content hashing")
	cmd.Flags().BoolVar(&fix, "fix", false, "quarantine orphans and clean stale temporary files")
	return cmd
}

func doctorExit(res *vault.DoctorResult) error {
	if res.Errors > 0 {
		return exitWith(2, nil)
	}
	if res.Warns > 0 {
		return exitWith(1, nil)
	}
	return nil
}

func newMergeCmd() *cobra.Command {
	var (
		all    bool
		into   string
		dryRun bool
	)
	cmd := &cobra.Command{
		Use:   "merge [vault...]",
		Short: "Merge missing blobs between vaults",
		Long:  "Copy blobs that are missing in the target vault. Identical UUIDs with identical content are merged (tags are unioned); conflicting content is never overwritten.",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(true)
			if err != nil {
				return err
			}
			target := rt.def
			if into != "" {
				target, err = rt.findVault(into, true)
				if err != nil {
					return err
				}
			}
			seen := map[string]bool{target.Path: true}
			var sources []*vault.Vault
			if all {
				for _, v := range rt.vaults {
					if !seen[v.Path] {
						seen[v.Path] = true
						sources = append(sources, v)
					}
				}
			}
			for _, arg := range args {
				v, err := rt.findVault(arg, true)
				if err != nil {
					return err
				}
				if !seen[v.Path] {
					seen[v.Path] = true
					sources = append(sources, v)
				}
			}
			if len(sources) == 0 {
				return errors.New("nothing to merge: specify a source vault or use --all")
			}
			res, err := vault.Merge(target, sources, vault.MergeOptions{DryRun: dryRun})
			if err != nil {
				return err
			}
			if jsonOutput {
				if err := ui.JSON(os.Stdout, res); err != nil {
					return err
				}
			} else {
				if dryRun {
					ui.Noticef("dry run: no data was written")
				}
				ui.Successf("target %s: copied %d, repaired %d, merged %d, skipped %d", res.Target, res.Copied, res.Repaired, res.Merged, res.Skipped)
				if len(res.Conflicts) > 0 {
					rows := make([][]string, 0, len(res.Conflicts))
					for _, c := range res.Conflicts {
						rows = append(rows, []string{ui.ShortID(c.ID), c.Name, c.Message})
					}
					ui.Table([]string{"ID", "NAME", "CONFLICT"}, rows)
				}
			}
			if len(res.Conflicts) > 0 {
				return exitWith(2, nil)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "merge every registered vault into the target")
	cmd.Flags().StringVar(&into, "into", "", "target vault (default: default vault)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show what would happen")
	return cmd
}

func newGCCmd() *cobra.Command {
	var (
		older  string
		dryRun bool
		yes    bool
	)
	cmd := &cobra.Command{
		Use:   "gc",
		Short: "Remove old trash, stale temporary files and dead view links",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			age, err := parseAge(older)
			if err != nil {
				return err
			}
			rt, err := loadRuntime(false)
			if err != nil {
				return err
			}
			if len(rt.vaults) == 0 {
				return errors.New("no usable vaults")
			}
			cutoff := time.Now().Add(-age)
			type candidate struct {
				v    *vault.Vault
				path string
				size int64
				kind string
			}
			var candidates []candidate
			known := make(map[string]bool)
			for _, v := range rt.vaults {
				entries, _ := v.ScanEntries()
				for _, e := range entries {
					known[e.ID] = true
				}
				trashDir := filepath.Join(v.Meta, "trash")
				if items, err := os.ReadDir(trashDir); err == nil {
					for _, item := range items {
						if !item.IsDir() {
							continue
						}
						dir := filepath.Join(trashDir, item.Name())
						info, err := os.Stat(dir)
						if err != nil || info.ModTime().After(cutoff) {
							continue
						}
						candidates = append(candidates, candidate{v: v, path: dir, size: pathSize(dir), kind: "trash"})
					}
				}
				tmpDir := v.TmpDir()
				if items, err := os.ReadDir(tmpDir); err == nil {
					for _, item := range items {
						path := filepath.Join(tmpDir, item.Name())
						info, err := item.Info()
						if err != nil || info.ModTime().After(time.Now().Add(-24*time.Hour)) {
							continue
						}
						candidates = append(candidates, candidate{v: v, path: path, size: pathSize(path), kind: "tmp"})
					}
				}
			}
			cacheDir, err := cfg.CacheDir()
			if err == nil {
				viewRoot := filepath.Join(cacheDir, "open")
				if items, err := os.ReadDir(viewRoot); err == nil {
					for _, item := range items {
						if !item.IsDir() {
							continue
						}
						if known[item.Name()] {
							continue
						}
						candidates = append(candidates, candidate{path: filepath.Join(viewRoot, item.Name()), size: pathSize(filepath.Join(viewRoot, item.Name())), kind: "cache"})
					}
				}
			}
			var freed int64
			for _, c := range candidates {
				freed += c.size
			}
			if jsonOutput && dryRun {
				return ui.JSON(os.Stdout, map[string]any{"dry_run": true, "items": len(candidates), "bytes": freed})
			}
			if len(candidates) == 0 {
				if jsonOutput {
					return ui.JSON(os.Stdout, map[string]any{"removed": 0, "bytes": 0})
				}
				ui.Noticef("nothing to clean")
				return nil
			}
			if !dryRun {
				ok, err := ui.Confirm(fmt.Sprintf("Permanently remove %s (%s)?", ui.Plural(len(candidates), "item", "items"), ui.HumanSize(freed)), yes)
				if err != nil {
					return err
				}
				if !ok {
					ui.Noticef("cancelled")
					return nil
				}
				// Lock all affected vaults before deleting trash/tmp.
				locks := make(map[string]func())
				for _, c := range candidates {
					if c.v == nil || locks[c.v.Path] != nil {
						continue
					}
					lock, err := c.v.Lock()
					if err != nil {
						return err
					}
					locks[c.v.Path] = func() { c.v.Unlock(lock) }
				}
				defer func() {
					for _, unlock := range locks {
						unlock()
					}
				}()
				for _, c := range candidates {
					if err := os.RemoveAll(c.path); err != nil {
						ui.Warnf("remove %s: %v", c.path, err)
					}
				}
			}
			if jsonOutput {
				return ui.JSON(os.Stdout, map[string]any{"dry_run": dryRun, "removed": len(candidates), "bytes": freed})
			}
			if dryRun {
				ui.Noticef("dry run: %s, %s", ui.Plural(len(candidates), "item", "items"), ui.HumanSize(freed))
			} else {
				ui.Successf("removed %s (%s)", ui.Plural(len(candidates), "item", "items"), ui.HumanSize(freed))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&older, "older", "720h", "minimum trash age (for example 720h or 30d)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show what would be removed")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return cmd
}

func parseAge(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if strings.HasSuffix(s, "d") {
		days, err := strconv.ParseFloat(strings.TrimSuffix(s, "d"), 64)
		if err != nil || days < 0 {
			return 0, fmt.Errorf("invalid age %q", s)
		}
		return time.Duration(days * 24 * float64(time.Hour)), nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("invalid age %q: %w", s, err)
	}
	if d < 0 {
		return 0, fmt.Errorf("invalid age %q", s)
	}
	return d, nil
}

func pathSize(path string) int64 {
	var total int64
	_ = filepath.WalkDir(path, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if info, err := d.Info(); err == nil && !info.IsDir() {
			total += info.Size()
		}
		return nil
	})
	return total
}

type dedupeGroup struct {
	Kind   string   `json:"kind"`
	Hash   string   `json:"hash"`
	Size   int64    `json:"size"`
	Wasted int64    `json:"wasted"`
	IDs    []string `json:"ids"`
	Names  []string `json:"names"`
}

func newDedupeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "dedupe",
		Short: "Report identical content stored under different ids",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(true)
			if err != nil {
				return err
			}
			views, scanErrs := rt.allEntries("")
			scanWarnings(scanErrs)
			type key struct {
				kind string
				hash string
			}
			groups := make(map[key][]entryView)
			for _, view := range views {
				k := key{kind: string(view.Kind), hash: entryHashValue(view.Entry)}
				groups[k] = append(groups[k], view)
			}
			out := make([]dedupeGroup, 0)
			for k, group := range groups {
				if len(group) < 2 {
					continue
				}
				sort.Slice(group, func(i, j int) bool { return group[i].ImportedAt.Before(group[j].ImportedAt) })
				g := dedupeGroup{Kind: k.kind, Hash: k.hash, Size: group[0].Size, Wasted: group[0].Size * int64(len(group)-1)}
				for _, view := range group {
					g.IDs = append(g.IDs, view.ID)
					g.Names = append(g.Names, view.Name)
				}
				out = append(out, g)
			}
			sort.Slice(out, func(i, j int) bool { return out[i].Wasted > out[j].Wasted })
			if jsonOutput {
				return ui.JSON(os.Stdout, out)
			}
			if len(out) == 0 {
				ui.Successf("no duplicate content found")
				return nil
			}
			var wasted int64
			rows := make([][]string, 0, len(out))
			for _, g := range out {
				wasted += g.Wasted
				rows = append(rows, []string{ui.ShortID(g.Hash), g.Kind, ui.HumanSize(g.Size), ui.HumanSize(g.Wasted), strings.Join(g.IDs, ", ")})
			}
			ui.Table([]string{"HASH", "TYPE", "SIZE", "WASTED", "IDS"}, rows)
			ui.Noticef("%s, %s can be reclaimed by removing duplicates", ui.Plural(len(out), "duplicate group", "duplicate groups"), ui.HumanSize(wasted))
			return nil
		},
	}
}

type vaultStats struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	Blobs      int    `json:"blobs"`
	Files      int    `json:"files"`
	Dirs       int    `json:"dirs"`
	Size       int64  `json:"size"`
	UniqueSize int64  `json:"unique_size"`
	Trash      int    `json:"trash"`
	TrashSize  int64  `json:"trash_size"`
}

func newStatsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "stats",
		Short: "Show vault statistics",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(false)
			if err != nil {
				return err
			}
			if len(rt.vaults) == 0 {
				return errors.New("no usable vaults")
			}
			out := make([]vaultStats, 0)
			var total vaultStats
			globalUnique := make(map[string]bool)
			for _, v := range rt.vaults {
				st := vaultStats{Name: v.Name(), Path: v.Path}
				entries, scanErrs := v.ScanEntries()
				scanWarnings(scanErrs)
				unique := map[string]bool{}
				for _, e := range entries {
					st.Blobs++
					st.Size += e.Size
					if e.Kind == vault.KindDir {
						st.Dirs++
					} else {
						st.Files++
					}
					k := string(e.Kind) + ":" + entryHashValue(e)
					if !unique[k] {
						unique[k] = true
						st.UniqueSize += e.Size
					}
					if !globalUnique[k] {
						globalUnique[k] = true
						total.UniqueSize += e.Size
					}
				}
				trashDir := filepath.Join(v.Meta, "trash")
				if items, err := os.ReadDir(trashDir); err == nil {
					for _, item := range items {
						if item.IsDir() {
							st.Trash++
							st.TrashSize += pathSize(filepath.Join(trashDir, item.Name()))
						}
					}
				}
				out = append(out, st)
				total.Blobs += st.Blobs
				total.Files += st.Files
				total.Dirs += st.Dirs
				total.Size += st.Size
				total.Trash += st.Trash
				total.TrashSize += st.TrashSize
			}
			total.Name = "total"
			if jsonOutput {
				return ui.JSON(os.Stdout, map[string]any{"vaults": out, "total": total})
			}
			rows := make([][]string, 0, len(out)+1)
			for _, st := range out {
				rows = append(rows, []string{st.Name, fmt.Sprintf("%d", st.Blobs), fmt.Sprintf("%d/%d", st.Files, st.Dirs), ui.HumanSize(st.Size), ui.HumanSize(st.UniqueSize), fmt.Sprintf("%d", st.Trash), ui.HumanSize(st.TrashSize)})
			}
			rows = append(rows, []string{"total", fmt.Sprintf("%d", total.Blobs), fmt.Sprintf("%d/%d", total.Files, total.Dirs), ui.HumanSize(total.Size), ui.HumanSize(total.UniqueSize), fmt.Sprintf("%d", total.Trash), ui.HumanSize(total.TrashSize)})
			ui.Table([]string{"VAULT", "BLOBS", "FILES/DIRS", "SIZE", "UNIQUE", "TRASH", "TRASH SIZE"}, rows)
			return nil
		},
	}
}

func newRecentCmd() *cobra.Command {
	opts := &listOptions{sortBy: "imported", limit: 20}
	cmd := &cobra.Command{
		Use:   "recent",
		Short: "Show recently imported blobs",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(true)
			if err != nil {
				return err
			}
			return runList(rt, *opts)
		},
	}
	cmd.Flags().StringVar(&opts.vault, "vault", "", "limit to one vault")
	cmd.Flags().IntVar(&opts.limit, "limit", 20, "number of blobs to show")
	cmd.Flags().BoolVar(&opts.ids, "ids", false, "print full ids only")
	cmd.Flags().BoolVar(&opts.long, "long", false, "show full ids")
	return cmd
}

func newPickCmd() *cobra.Command {
	var (
		vaultRef string
		openIt   bool
		app      bool
	)
	cmd := &cobra.Command{
		Use:   "pick",
		Short: "Select a blob with fzf",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if _, err := exec.LookPath("fzf"); err != nil {
				return errors.New("fzf is not installed")
			}
			rt, err := loadRuntime(true)
			if err != nil {
				return err
			}
			if _, err := rt.matchingVaults(vaultRef); err != nil {
				return err
			}
			views, scanErrs := rt.allEntries(vaultRef)
			scanWarnings(scanErrs)
			if len(views) == 0 {
				return errors.New("no blobs found")
			}
			sortEntryViews(views, "imported", true)
			var input strings.Builder
			for _, view := range views {
				name := strings.ReplaceAll(view.Name, "\t", " ")
				fmt.Fprintf(&input, "%s\t%s\t%s\t%s\t%s\n", view.ID, name, view.Kind, ui.HumanSize(view.Size), view.VaultName)
			}
			exe, err := os.Executable()
			if err != nil {
				exe = "data"
			}
			preview := shellQuote(exe) + " show {1}"
			argsFzf := []string{"--delimiter=\t", "--with-nth=2..", "--height=80%", "--reverse", "--preview=" + preview}
			run := exec.Command("fzf", argsFzf...)
			run.Stdin = strings.NewReader(input.String())
			var out bytes.Buffer
			run.Stdout = &out
			run.Stderr = os.Stderr
			if err := run.Run(); err != nil {
				if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 130 {
					return nil
				}
				return err
			}
			line := strings.TrimSpace(out.String())
			if line == "" {
				return nil
			}
			id := strings.SplitN(line, "\t", 2)[0]
			loc, err := rt.resolveOne(id, vaultRef)
			if err != nil {
				return err
			}
			if openIt {
				if app {
					return opener.OpenApp(loc.Entry, loc.Vault.DataPath(loc.Entry.ID))
				}
				return opener.Reveal(loc.Entry, loc.Vault.DataPath(loc.Entry.ID), false)
			}
			if jsonOutput {
				return ui.JSON(os.Stdout, viewFor(loc))
			}
			fmt.Println(loc.Entry.ID)
			return nil
		},
	}
	cmd.Flags().StringVar(&vaultRef, "vault", "", "limit to one vault")
	cmd.Flags().BoolVar(&openIt, "open", false, "open the selected blob in the file manager")
	cmd.Flags().BoolVar(&app, "app", false, "with --open, use the default application")
	return cmd
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

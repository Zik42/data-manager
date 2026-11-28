package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Zik42/data-manager/internal/opener"
	"github.com/Zik42/data-manager/internal/ui"
	"github.com/Zik42/data-manager/internal/vault"
)

func newImportCmd() *cobra.Command {
	var (
		name     string
		tags     []string
		note     string
		move     bool
		dedupe   bool
		pick     bool
		vaultRef string
	)
	cmd := &cobra.Command{
		Use:   "import [--pick [start-dir]] | <file|dir|->...",
		Short: "Import files or directory trees as blobs",
		Long:  "Import files or directories. With --pick, open yazi and select one or more paths interactively. A directory becomes one UUID-named directory blob with its contents preserved as-is. Use - to read a file from stdin.",
		Args: func(cmd *cobra.Command, args []string) error {
			if pick {
				if len(args) > 1 {
					return errors.New("--pick accepts at most one starting directory")
				}
				return nil
			}
			return cobra.MinimumNArgs(1)(cmd, args)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if name != "" && (len(args) > 1 || pick) {
				return errors.New("--name can only be used with a single explicit input")
			}
			if move {
				for _, arg := range args {
					if arg == "-" {
						return errors.New("--move cannot be used with stdin")
					}
				}
			}
			rt, err := loadRuntime(true)
			if err != nil {
				return err
			}
			target := rt.def
			if vaultRef != "" {
				target, err = rt.findVault(vaultRef, false)
				if err != nil {
					return err
				}
			}
			opts := vault.ImportOptions{
				Name:         name,
				Tags:         vault.NormalizeTags(tags),
				Note:         note,
				Move:         move,
				Dedupe:       dedupe,
				SearchVaults: rt.vaults,
			}
			paths := args
			if pick {
				start := ""
				if len(args) == 1 {
					start = args[0]
				}
				picked, err := opener.PickYazi(start)
				if err != nil {
					return err
				}
				if len(picked) == 0 {
					if jsonOutput {
						return ui.JSON(os.Stdout, []importOutput{})
					}
					if !quiet {
						ui.Noticef("no files selected")
					}
					return nil
				}
				paths = picked
			}
			outputs := make([]importOutput, 0, len(paths))
			for _, arg := range paths {
				var res *vault.ImportResult
				if arg == "-" {
					res, err = target.ImportReader(os.Stdin, name, opts)
				} else {
					res, err = target.ImportPath(arg, opts)
				}
				if err != nil {
					return err
				}
				for _, warning := range res.Warnings {
					ui.Warnf("%s", warning)
				}
				out := importOutput{
					ID:       res.Entry.ID,
					Name:     res.Entry.Name,
					Kind:     string(res.Entry.Kind),
					Size:     res.Entry.Size,
					Vault:    res.Vault.Path,
					Path:     res.Vault.DataPath(res.Entry.ID),
					Deduped:  res.Deduped,
					Warnings: res.Warnings,
				}
				outputs = append(outputs, out)
				if !jsonOutput {
					fmt.Println(out.ID)
					if !quiet {
						if out.Deduped {
							ui.Successf("reused %s (%s, %s) from %s", out.ID, out.Name, ui.HumanSize(out.Size), out.Vault)
						} else {
							ui.Successf("imported %s as %s (%s, %s)", out.Name, out.ID, out.Kind, ui.HumanSize(out.Size))
						}
					}
				}
			}
			if jsonOutput {
				return ui.JSON(os.Stdout, outputs)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "display name (single input only)")
	cmd.Flags().StringArrayVarP(&tags, "tag", "t", nil, "tag to attach (repeatable)")
	cmd.Flags().StringVarP(&note, "note", "m", "", "note to attach")
	cmd.Flags().BoolVar(&move, "move", false, "remove the source after a successful import")
	cmd.Flags().BoolVar(&dedupe, "dedupe", false, "reuse an existing blob with identical content")
	cmd.Flags().BoolVarP(&pick, "pick", "p", false, "choose files or directories with yazi (multiple selection)")
	cmd.Flags().StringVar(&vaultRef, "vault", "", "import into a specific vault (default: default vault)")
	return cmd
}

type importOutput struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Kind     string   `json:"kind"`
	Size     int64    `json:"size"`
	Vault    string   `json:"vault"`
	Path     string   `json:"path"`
	Deduped  bool     `json:"deduped"`
	Warnings []string `json:"warnings,omitempty"`
}

func newGetCmd() *cobra.Command {
	var vaultRef string
	cmd := &cobra.Command{
		Use:   "get <id|prefix>",
		Short: "Print the path to a blob",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(true)
			if err != nil {
				return err
			}
			loc, err := rt.resolveOne(args[0], vaultRef)
			if err != nil {
				return err
			}
			path := loc.Vault.DataPath(loc.Entry.ID)
			if jsonOutput {
				return ui.JSON(os.Stdout, viewFor(loc))
			}
			fmt.Println(path)
			return nil
		},
	}
	cmd.Flags().StringVar(&vaultRef, "vault", "", "limit lookup to one vault")
	return cmd
}

type viewOutput struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Vault string `json:"vault"`
	Path  string `json:"path"`
	Raw   string `json:"raw"`
}

func newViewCmd() *cobra.Command {
	var (
		vaultRef string
		raw      bool
	)
	cmd := &cobra.Command{
		Use:   "view <id|prefix>",
		Short: "Print the path that open would use",
		Long:  "Print the path that `data open` would pass to yazi or a file manager. For files this is a disposable symlink with the original name and extension; directories use their real path. Use --raw for the actual UUID path.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(true)
			if err != nil {
				return err
			}
			loc, err := rt.resolveOne(args[0], vaultRef)
			if err != nil {
				return err
			}
			dataPath := loc.Vault.DataPath(loc.Entry.ID)
			path, err := opener.ViewPath(loc.Entry, dataPath, raw)
			if err != nil {
				return err
			}
			if jsonOutput {
				return ui.JSON(os.Stdout, viewOutput{
					ID: loc.Entry.ID, Name: loc.Entry.Name, Kind: string(loc.Entry.Kind),
					Vault: loc.Vault.Path, Path: path, Raw: dataPath,
				})
			}
			fmt.Println(path)
			return nil
		},
	}
	cmd.Flags().StringVar(&vaultRef, "vault", "", "limit lookup to one vault")
	cmd.Flags().BoolVar(&raw, "raw", false, "print the actual UUID path")
	return cmd
}

func newOpenCmd() *cobra.Command {
	var (
		vaultRef string
		app      bool
		with     string
		raw      bool
		printIt  bool
	)
	cmd := &cobra.Command{
		Use:   "open <id|prefix>",
		Short: "Open a blob in yazi or a file manager",
		Long:  "Open a blob in yazi when it is installed and a terminal is available, otherwise fall back to a GUI file manager. File blobs are shown through a disposable symlink with their original name and extension. Use --app to open with the default application, --with for a specific one, or --raw to show the UUID path.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if app && with != "" {
				return errors.New("--app and --with are mutually exclusive")
			}
			rt, err := loadRuntime(true)
			if err != nil {
				return err
			}
			loc, err := rt.resolveOne(args[0], vaultRef)
			if err != nil {
				return err
			}
			dataPath := loc.Vault.DataPath(loc.Entry.ID)
			if printIt {
				path, err := opener.ViewPath(loc.Entry, dataPath, raw)
				if err != nil {
					return err
				}
				fmt.Println(path)
				return nil
			}
			if jsonOutput {
				if err := ui.JSON(os.Stdout, viewFor(loc)); err != nil {
					return err
				}
			}
			switch {
			case with != "":
				return opener.OpenWith(with, loc.Entry, dataPath)
			case app:
				return opener.OpenApp(loc.Entry, dataPath)
			default:
				return opener.Reveal(loc.Entry, dataPath, raw)
			}
		},
	}
	cmd.Flags().StringVar(&vaultRef, "vault", "", "limit lookup to one vault")
	cmd.Flags().BoolVar(&app, "app", false, "open with the default application")
	cmd.Flags().StringVar(&with, "with", "", "open with a specific application")
	cmd.Flags().BoolVar(&raw, "raw", false, "open the actual UUID path instead of the pretty name")
	cmd.Flags().BoolVar(&printIt, "print", false, "print the path that would be opened instead of opening it")
	return cmd
}

type listOptions struct {
	tags    []string
	exts    []string
	kind    string
	vault   string
	sortBy  string
	reverse bool
	limit   int
	ids     bool
	long    bool
	query   string
}

func newListCmd() *cobra.Command {
	opts := &listOptions{sortBy: "imported"}
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List blobs",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(true)
			if err != nil {
				return err
			}
			return runList(rt, *opts)
		},
	}
	addListFlags(cmd, opts)
	return cmd
}

func newFindCmd() *cobra.Command {
	opts := &listOptions{sortBy: "imported"}
	cmd := &cobra.Command{
		Use:   "find <query>",
		Short: "Search blobs by name, tags or note",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.query = args[0]
			rt, err := loadRuntime(true)
			if err != nil {
				return err
			}
			return runList(rt, *opts)
		},
	}
	addListFlags(cmd, opts)
	return cmd
}

func addListFlags(cmd *cobra.Command, opts *listOptions) {
	cmd.Flags().StringArrayVarP(&opts.tags, "tag", "t", nil, "filter by tag (repeatable, all must match)")
	cmd.Flags().StringArrayVar(&opts.exts, "ext", nil, "filter by extension (repeatable or comma-separated)")
	cmd.Flags().StringVar(&opts.kind, "kind", "", "filter by kind: file or dir")
	cmd.Flags().StringVar(&opts.vault, "vault", "", "limit to one vault")
	cmd.Flags().StringVar(&opts.sortBy, "sort", opts.sortBy, "sort by imported, name, size, created or id")
	cmd.Flags().BoolVar(&opts.reverse, "reverse", false, "reverse the default sort order")
	cmd.Flags().IntVar(&opts.limit, "limit", 0, "limit the number of rows")
	cmd.Flags().BoolVar(&opts.ids, "ids", false, "print full ids only")
	cmd.Flags().BoolVar(&opts.long, "long", false, "show full ids in the table")
}

func runList(rt *appCtx, opts listOptions) error {
	if opts.kind != "" && opts.kind != string(vault.KindFile) && opts.kind != string(vault.KindDir) {
		return fmt.Errorf("invalid --kind %q (use file or dir)", opts.kind)
	}
	switch opts.sortBy {
	case "imported", "name", "size", "created", "id":
	default:
		return fmt.Errorf("invalid --sort %q", opts.sortBy)
	}
	if _, err := rt.matchingVaults(opts.vault); err != nil {
		return err
	}
	views, scanErrs := rt.allEntries(opts.vault)
	scanWarnings(scanErrs)
	exts := normalizeExts(opts.exts)
	filtered := views[:0]
	query := strings.ToLower(strings.TrimSpace(opts.query))
	for _, view := range views {
		if opts.kind != "" && string(view.Kind) != opts.kind {
			continue
		}
		if !hasAllTags(view.Entry, opts.tags) {
			continue
		}
		if len(exts) > 0 && !hasAnyExt(view.Entry, exts) {
			continue
		}
		if query != "" && !matchesQuery(view.Entry, query) {
			continue
		}
		filtered = append(filtered, view)
	}
	views = filtered
	defaultDescending := opts.sortBy == "imported"
	descending := defaultDescending
	if opts.reverse {
		descending = !descending
	}
	sortEntryViews(views, opts.sortBy, descending)
	if opts.limit > 0 && len(views) > opts.limit {
		views = views[:opts.limit]
	}

	if opts.ids {
		for _, view := range views {
			fmt.Println(view.ID)
		}
		return nil
	}
	if jsonOutput {
		return ui.JSON(os.Stdout, views)
	}
	if len(views) == 0 {
		ui.Noticef("no blobs found")
		return nil
	}
	multiVault := len(rt.vaults) > 1
	headers := []string{"ID", "NAME", "TYPE", "SIZE", "TAGS"}
	if multiVault {
		headers = append(headers, "VAULT")
	}
	rows := make([][]string, 0, len(views))
	for _, view := range views {
		id := ui.ShortID(view.ID)
		if opts.long {
			id = view.ID
		}
		row := []string{id, view.Name, string(view.Kind), ui.HumanSize(view.Size), formatTags(view.Tags)}
		if multiVault {
			row = append(row, view.VaultName)
		}
		rows = append(rows, row)
	}
	ui.Table(headers, rows)
	return nil
}

func normalizeExts(values []string) []string {
	seen := make(map[string]bool)
	var out []string
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			part = strings.ToLower(strings.TrimSpace(part))
			part = strings.TrimPrefix(part, ".")
			if part == "" {
				continue
			}
			ext := "." + part
			if !seen[ext] {
				seen[ext] = true
				out = append(out, ext)
			}
		}
	}
	return out
}

func hasAnyExt(e *vault.Entry, exts []string) bool {
	if e.Kind != vault.KindFile || e.Ext == "" {
		return false
	}
	ext := strings.ToLower(e.Ext)
	if !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}
	name := strings.ToLower(e.Name)
	for _, want := range exts {
		if ext == want || strings.HasSuffix(name, want) {
			return true
		}
	}
	return false
}

func hasAllTags(e *vault.Entry, tags []string) bool {
	for _, tag := range tags {
		found := false
		for _, existing := range e.Tags {
			if existing == tag {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func matchesQuery(e *vault.Entry, query string) bool {
	if strings.Contains(strings.ToLower(e.Name), query) ||
		strings.Contains(strings.ToLower(e.Note), query) {
		return true
	}
	for _, tag := range e.Tags {
		if strings.Contains(strings.ToLower(tag), query) {
			return true
		}
	}
	return false
}

func newShowCmd() *cobra.Command {
	var vaultRef string
	cmd := &cobra.Command{
		Use:   "show <id|prefix>",
		Short: "Show blob metadata",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(true)
			if err != nil {
				return err
			}
			loc, err := rt.resolveOne(args[0], vaultRef)
			if err != nil {
				return err
			}
			if jsonOutput {
				return ui.JSON(os.Stdout, viewFor(loc))
			}
			e := loc.Entry
			fmt.Printf("%s %s\n", ui.Bold("ID:"), e.ID)
			fmt.Printf("%s %s\n", ui.Bold("Name:"), e.Name)
			fmt.Printf("%s %s\n", ui.Bold("Kind:"), e.Kind)
			fmt.Printf("%s %s (%d bytes)\n", ui.Bold("Size:"), ui.HumanSize(e.Size), e.Size)
			fmt.Printf("%s %s\n", ui.Bold("Vault:"), loc.Vault.Path)
			fmt.Printf("%s %s\n", ui.Bold("Path:"), loc.Vault.DataPath(e.ID))
			if e.Kind == vault.KindFile {
				fmt.Printf("%s %s\n", ui.Bold("MIME:"), emptyDash(e.MIME))
				fmt.Printf("%s %s\n", ui.Bold("SHA256:"), e.SHA256)
			} else {
				fmt.Printf("%s %d\n", ui.Bold("Files:"), e.FileCount)
				fmt.Printf("%s %s\n", ui.Bold("Tree SHA256:"), e.TreeSHA256)
			}
			fmt.Printf("%s %s\n", ui.Bold("Mode:"), fmt.Sprintf("%04o", e.Mode))
			fmt.Printf("%s %s\n", ui.Bold("Created:"), formatTime(e.CreatedAt))
			fmt.Printf("%s %s\n", ui.Bold("Imported:"), formatTime(e.ImportedAt))
			fmt.Printf("%s %s\n", ui.Bold("Tags:"), formatTags(e.Tags))
			if e.Note != "" {
				fmt.Printf("%s %s\n", ui.Bold("Note:"), e.Note)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&vaultRef, "vault", "", "limit lookup to one vault")
	return cmd
}

func newCatCmd() *cobra.Command {
	var vaultRef string
	cmd := &cobra.Command{
		Use:   "cat <id|prefix>",
		Short: "Write file blob contents to stdout",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(true)
			if err != nil {
				return err
			}
			loc, err := rt.resolveOne(args[0], vaultRef)
			if err != nil {
				return err
			}
			if loc.Entry.Kind != vault.KindFile {
				return errors.New("cat only works with file blobs")
			}
			f, err := os.Open(loc.Vault.DataPath(loc.Entry.ID))
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = io.Copy(os.Stdout, f)
			return err
		},
	}
	cmd.Flags().StringVar(&vaultRef, "vault", "", "limit lookup to one vault")
	return cmd
}

func newExportCmd() *cobra.Command {
	var (
		vaultRef string
		force    bool
	)
	cmd := &cobra.Command{
		Use:   "export <id|prefix> [dest]",
		Short: "Copy a blob out with its original name",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(true)
			if err != nil {
				return err
			}
			loc, err := rt.resolveOne(args[0], vaultRef)
			if err != nil {
				return err
			}
			dest := ""
			if len(args) == 2 {
				dest = args[1]
			}
			target, err := loc.Vault.Export(loc.Entry, dest, force)
			if err != nil {
				return err
			}
			if jsonOutput {
				return ui.JSON(os.Stdout, map[string]string{"id": loc.Entry.ID, "path": target})
			}
			fmt.Println(target)
			return nil
		},
	}
	cmd.Flags().StringVar(&vaultRef, "vault", "", "limit lookup to one vault")
	cmd.Flags().BoolVar(&force, "force", false, "overwrite an existing destination")
	return cmd
}

func newRenameCmd() *cobra.Command {
	var vaultRef string
	cmd := &cobra.Command{
		Use:   "rename <id|prefix> <name>",
		Short: "Change a blob's display name",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			name, err := vault.SanitizeName(args[1])
			if err != nil {
				return err
			}
			rt, err := loadRuntime(true)
			if err != nil {
				return err
			}
			loc, err := rt.resolveOne(args[0], vaultRef)
			if err != nil {
				return err
			}
			_, err = rt.updateEntry(loc, func(e *vault.Entry) bool {
				e.Name = name
				if e.Kind == vault.KindFile {
					e.Ext = filepath.Ext(name)
				} else {
					e.Ext = ""
				}
				return true
			})
			if err != nil {
				return err
			}
			updated, err := rt.resolveOne(loc.Entry.ID, vaultRef)
			if err != nil {
				return err
			}
			if jsonOutput {
				return ui.JSON(os.Stdout, viewFor(updated))
			}
			ui.Successf("renamed %s to %s", loc.Entry.ID, name)
			return nil
		},
	}
	cmd.Flags().StringVar(&vaultRef, "vault", "", "limit lookup to one vault")
	return cmd
}

func newTagCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "tag",
		Short: "Manage blob tags",
	}
	cmd.AddCommand(newTagAddCmd(), newTagRemoveCmd(), newTagListCmd())
	return cmd
}

func newTagAddCmd() *cobra.Command {
	var vaultRef string
	cmd := &cobra.Command{
		Use:   "add <id|prefix> <tag>...",
		Short: "Add tags",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return changeTags(args[0], args[1:], vaultRef, true)
		},
	}
	cmd.Flags().StringVar(&vaultRef, "vault", "", "limit lookup to one vault")
	return cmd
}

func newTagRemoveCmd() *cobra.Command {
	var vaultRef string
	cmd := &cobra.Command{
		Use:   "rm <id|prefix> <tag>...",
		Short: "Remove tags",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return changeTags(args[0], args[1:], vaultRef, false)
		},
	}
	cmd.Flags().StringVar(&vaultRef, "vault", "", "limit lookup to one vault")
	return cmd
}

func newTagListCmd() *cobra.Command {
	var vaultRef string
	cmd := &cobra.Command{
		Use:   "list <id|prefix>",
		Short: "List tags",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(true)
			if err != nil {
				return err
			}
			loc, err := rt.resolveOne(args[0], vaultRef)
			if err != nil {
				return err
			}
			if jsonOutput {
				return ui.JSON(os.Stdout, loc.Entry.Tags)
			}
			for _, tag := range loc.Entry.Tags {
				fmt.Println(tag)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&vaultRef, "vault", "", "limit lookup to one vault")
	return cmd
}

func changeTags(prefix string, tags []string, vaultRef string, add bool) error {
	rt, err := loadRuntime(true)
	if err != nil {
		return err
	}
	loc, err := rt.resolveOne(prefix, vaultRef)
	if err != nil {
		return err
	}
	tags = vault.NormalizeTags(tags)
	if len(tags) == 0 {
		return errors.New("no non-empty tags given")
	}
	changed, err := rt.updateEntry(loc, func(e *vault.Entry) bool {
		if add {
			return vault.AddTags(e, tags)
		}
		return vault.RemoveTags(e, tags)
	})
	if err != nil {
		return err
	}
	if jsonOutput {
		updated, err := rt.resolveOne(loc.Entry.ID, vaultRef)
		if err != nil {
			return err
		}
		return ui.JSON(os.Stdout, viewFor(updated))
	}
	if changed {
		ui.Successf("updated tags for %s", loc.Entry.ID)
	} else {
		ui.Noticef("tags unchanged")
	}
	return nil
}

func newRmCmd() *cobra.Command {
	var (
		vaultRef string
		hard     bool
		yes      bool
	)
	cmd := &cobra.Command{
		Use:   "rm <id|prefix>",
		Short: "Move a blob to the trash or delete it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(true)
			if err != nil {
				return err
			}
			loc, err := rt.resolveOne(args[0], vaultRef)
			if err != nil {
				return err
			}
			action := "Move to trash"
			if hard {
				action = "Permanently delete"
			}
			ok, err := ui.Confirm(fmt.Sprintf("%s %s (%s, %s)?", action, loc.Entry.Name, loc.Entry.Kind, ui.HumanSize(loc.Entry.Size)), yes)
			if err != nil {
				return err
			}
			if !ok {
				ui.Noticef("cancelled")
				return nil
			}
			lock, err := loc.Vault.Lock()
			if err != nil {
				return err
			}
			defer loc.Vault.Unlock(lock)
			if err := loc.Vault.Remove(loc.Entry, hard); err != nil {
				return err
			}
			if jsonOutput {
				return ui.JSON(os.Stdout, map[string]any{"id": loc.Entry.ID, "hard": hard})
			}
			if hard {
				ui.Successf("deleted %s", loc.Entry.ID)
			} else {
				ui.Successf("moved %s to trash", loc.Entry.ID)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&vaultRef, "vault", "", "limit lookup to one vault")
	cmd.Flags().BoolVar(&hard, "hard", false, "delete permanently instead of using trash")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return cmd
}

func newRestoreCmd() *cobra.Command {
	var vaultRef string
	cmd := &cobra.Command{
		Use:   "restore <id|prefix>",
		Short: "Restore a blob from the trash",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(true)
			if err != nil {
				return err
			}
			loc, err := findTrash(rt, args[0], vaultRef)
			if err != nil {
				return err
			}
			lock, err := loc.Vault.Lock()
			if err != nil {
				return err
			}
			e, restoreErr := loc.Vault.Restore(loc.Entry.ID)
			loc.Vault.Unlock(lock)
			if restoreErr != nil {
				return restoreErr
			}
			if jsonOutput {
				return ui.JSON(os.Stdout, map[string]string{"id": e.ID, "name": e.Name})
			}
			ui.Successf("restored %s (%s)", e.Name, e.ID)
			return nil
		},
	}
	cmd.Flags().StringVar(&vaultRef, "vault", "", "limit lookup to one vault")
	return cmd
}

func findTrash(rt *appCtx, prefix, vaultRef string) (vault.Location, error) {
	vs, err := rt.matchingVaults(vaultRef)
	if err != nil {
		return vault.Location{}, err
	}
	prefix = strings.ToLower(strings.TrimSpace(prefix))
	type match struct {
		loc vault.Location
	}
	found := make(map[string][]match)
	for _, v := range vs {
		items, err := os.ReadDir(filepath.Join(v.Meta, "trash"))
		if err != nil {
			continue
		}
		for _, item := range items {
			if !item.IsDir() {
				continue
			}
			id := item.Name()
			if id != prefix && !strings.HasPrefix(id, prefix) {
				continue
			}
			e, err := v.LoadTrashEntry(id)
			if err != nil {
				continue
			}
			found[id] = append(found[id], match{loc: vault.Location{Vault: v, Entry: e}})
		}
	}
	if len(found) == 0 {
		return vault.Location{}, fmt.Errorf("blob %q not found in trash", prefix)
	}
	if len(found) > 1 {
		var ids []string
		for id := range found {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		return vault.Location{}, fmt.Errorf("prefix %q is ambiguous in trash: %s", prefix, strings.Join(ids, ", "))
	}
	for _, matches := range found {
		if rt.def != nil {
			for _, m := range matches {
				if m.loc.Vault.Path == rt.def.Path {
					return m.loc, nil
				}
			}
		}
		return matches[0].loc, nil
	}
	return vault.Location{}, errors.New("not found")
}

func newRehashCmd() *cobra.Command {
	var vaultRef string
	cmd := &cobra.Command{
		Use:   "rehash <id|prefix>",
		Short: "Recompute size and hashes after an in-place edit",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(true)
			if err != nil {
				return err
			}
			loc, err := rt.resolveOne(args[0], vaultRef)
			if err != nil {
				return err
			}
			lock, err := loc.Vault.Lock()
			if err != nil {
				return err
			}
			e, err := loc.Vault.LoadEntry(loc.Entry.ID)
			if err == nil {
				err = loc.Vault.Rehash(e)
			}
			loc.Vault.Unlock(lock)
			if err != nil {
				return err
			}
			if jsonOutput {
				return ui.JSON(os.Stdout, entryView{
					Entry: e, Vault: loc.Vault.Path, VaultName: loc.Vault.Name(), Path: loc.Vault.DataPath(e.ID),
				})
			}
			ui.Successf("rehashed %s (%s, %s)", e.ID, e.Kind, ui.HumanSize(e.Size))
			return nil
		},
	}
	cmd.Flags().StringVar(&vaultRef, "vault", "", "limit lookup to one vault")
	return cmd
}

func viewFor(loc vault.Location) entryView {
	return entryView{
		Entry:     loc.Entry,
		Vault:     loc.Vault.Path,
		VaultName: loc.Vault.Name(),
		Path:      loc.Vault.DataPath(loc.Entry.ID),
	}
}

func emptyDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

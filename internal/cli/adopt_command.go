package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/Zik42/data-manager/internal/ui"
	"github.com/Zik42/data-manager/pkg/vault"
)

type adoptOutput struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Kind     string   `json:"kind"`
	Size     int64    `json:"size"`
	Files    int      `json:"files,omitempty"`
	Source   string   `json:"source"`
	Vault    string   `json:"vault"`
	Path     string   `json:"path"`
	Warnings []string `json:"warnings,omitempty"`
}

type unadoptOutput struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Kind        string   `json:"kind"`
	Vault       string   `json:"vault"`
	Destination string   `json:"destination"`
	Warnings    []string `json:"warnings,omitempty"`
}

func newAdoptCmd() *cobra.Command {
	var (
		name     string
		tags     []string
		note     string
		vaultRef string
		undo     bool
		dryRun   bool
	)
	cmd := &cobra.Command{
		Use:   "adopt [--undo] <path> [dest]",
		Short: "Wrap an existing file or directory into a blob without copying",
		Long: "Adopt turns an existing file or directory into a blob by renaming it into the vault. " +
			"Unlike import, content is never copied, so the source and the vault must be on the same filesystem. " +
			"With --undo, move a blob back out to dest.",
		Args: func(cmd *cobra.Command, args []string) error {
			if undo {
				return cobra.ExactArgs(2)(cmd, args)
			}
			return cobra.ExactArgs(1)(cmd, args)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := loadRuntime(true)
			if err != nil {
				return err
			}
			if undo {
				return runUnadopt(rt, args[0], args[1], vaultRef)
			}
			return runAdopt(rt, args[0], vaultRef, name, tags, note, dryRun)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "display name (default: source base name)")
	cmd.Flags().StringArrayVarP(&tags, "tag", "t", nil, "tag to attach (repeatable)")
	cmd.Flags().StringVarP(&note, "note", "m", "", "note to attach")
	cmd.Flags().StringVar(&vaultRef, "vault", "", "adopt into a specific vault (default: default vault)")
	cmd.Flags().BoolVar(&undo, "undo", false, "move <id|prefix> back to <dest>")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show what would be adopted without changing anything")
	return cmd
}

func runAdopt(rt *appCtx, src, vaultRef, name string, tags []string, note string, dryRun bool) error {
	target := rt.def
	var err error
	if vaultRef != "" {
		target, err = rt.findVault(vaultRef, false)
		if err != nil {
			return err
		}
	}

	srcAbs, err := filepath.Abs(src)
	if err != nil {
		return err
	}
	srcAbs = filepath.Clean(srcAbs)
	info, err := os.Lstat(srcAbs)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to adopt symlink %s; use `data import --move`", src)
	}
	if !info.Mode().IsRegular() && !info.IsDir() {
		return errors.New("adopt accepts a regular file or a directory")
	}
	if vault.IsSubpath(target.Path, srcAbs) {
		return fmt.Errorf("refusing to adopt %s: it is inside vault %s", src, target.Path)
	}
	resolved := srcAbs
	if real, err := filepath.EvalSymlinks(srcAbs); err == nil {
		resolved = real
	}
	if info.IsDir() && vault.IsSubpath(resolved, target.Path) {
		return fmt.Errorf("refusing to adopt %s: the vault %s is inside it", src, target.Path)
	}
	if name == "" {
		name = filepath.Base(srcAbs)
	}
	if _, err := vault.SanitizeName(name); err != nil {
		return err
	}

	kind := vault.KindFile
	size := info.Size()
	files := 0
	if info.IsDir() {
		kind = vault.KindDir
		size, files, err = vault.DirStats(srcAbs)
		if err != nil {
			return err
		}
	}

	if dryRun {
		out := adoptOutput{
			Name:   name,
			Kind:   string(kind),
			Size:   size,
			Files:  files,
			Source: srcAbs,
			Vault:  target.Path,
		}
		if jsonOutput {
			return ui.JSON(os.Stdout, out)
		}
		if !quiet {
			ui.Noticef("would adopt %s as %s (%s, %s, %d files) into %s", srcAbs, name, kind, ui.HumanSize(size), files, target.Path)
		}
		return nil
	}

	lock, err := target.Lock()
	if err != nil {
		return err
	}
	defer target.Unlock(lock)

	res, err := target.AdoptPath(srcAbs, vault.AdoptOptions{
		Name: name,
		Tags: vault.NormalizeTags(tags),
		Note: note,
	})
	if err != nil {
		return err
	}
	out := adoptOutput{
		ID:     res.Entry.ID,
		Name:   res.Entry.Name,
		Kind:   string(res.Entry.Kind),
		Size:   res.Entry.Size,
		Files:  res.Entry.FileCount,
		Source: res.Source,
		Vault:  res.Vault.Path,
		Path:   res.Vault.ContentPath(res.Entry),
	}
	if jsonOutput {
		return ui.JSON(os.Stdout, out)
	}
	fmt.Println(out.ID)
	if !quiet {
		ui.Successf("adopted %s as blob %s (%s, %s, %d files)", out.Source, out.ID, out.Kind, ui.HumanSize(out.Size), out.Files)
	}
	return nil
}

func runUnadopt(rt *appCtx, id, dest, vaultRef string) error {
	loc, err := rt.resolveOne(id, vaultRef)
	if err != nil {
		return err
	}
	lock, err := loc.Vault.Lock()
	if err != nil {
		return err
	}
	defer loc.Vault.Unlock(lock)

	res, err := loc.Vault.Unadopt(loc.Entry.ID, dest)
	if err != nil {
		return err
	}
	for _, warning := range res.Warnings {
		ui.Warnf("%s", warning)
	}
	out := unadoptOutput{
		ID:          res.Entry.ID,
		Name:        res.Entry.Name,
		Kind:        string(res.Entry.Kind),
		Vault:       res.Vault.Path,
		Destination: res.Destination,
		Warnings:    res.Warnings,
	}
	if jsonOutput {
		return ui.JSON(os.Stdout, out)
	}
	fmt.Println(out.Destination)
	if !quiet {
		ui.Successf("moved blob %s back to %s", out.ID, out.Destination)
	}
	return nil
}

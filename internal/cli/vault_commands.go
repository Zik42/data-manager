package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	cfg "github.com/Zik42/data-manager/internal/config"
	"github.com/Zik42/data-manager/internal/ui"
	"github.com/Zik42/data-manager/internal/vault"
)

func newInitCmd() *cobra.Command {
	var name string
	var makeDefault bool
	cmd := &cobra.Command{
		Use:   "init [path]",
		Short: "Create a new vault and register it",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			path := ""
			if len(args) == 1 {
				path = args[0]
			} else {
				p, err := cfg.DefaultVaultPath()
				if err != nil {
					return err
				}
				path = p
			}
			path, err := cfg.Canonical(path)
			if err != nil {
				return err
			}
			if name != "" {
				name, err = vault.SanitizeName(name)
				if err != nil {
					return err
				}
			}
			wasVault := vault.IsVault(path)
			extra := 0
			if !wasVault {
				extra, _ = unmanagedRootEntries(path)
			}
			v, created, err := vault.Init(path, name)
			if err != nil {
				return err
			}
			c, err := cfg.Load()
			if err != nil {
				return err
			}
			added, err := c.AddVault(v.Path)
			if err != nil {
				return err
			}
			if makeDefault || c.DefaultVault == "" {
				if err := c.SetDefault(v.Path); err != nil {
					return err
				}
			}
			isDefault := pathEqual(c.DefaultVault, v.Path)
			if err := c.Save(); err != nil {
				return err
			}
			if extra > 0 {
				ui.Warnf("vault root already contains %d unmanaged entr%s; `data doctor` will list them", extra, pluralY(extra))
			}
			if jsonOutput {
				return ui.JSON(os.Stdout, map[string]any{
					"path":       v.Path,
					"id":         v.Config.ID,
					"name":       v.Name(),
					"created":    created,
					"registered": added,
					"default":    isDefault,
				})
			}
			if created {
				ui.Successf("vault %s initialized at %s", v.Name(), v.Path)
			} else {
				ui.Successf("vault %s already exists at %s", v.Name(), v.Path)
			}
			if isDefault {
				ui.Noticef("default vault: %s", v.Path)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "human-readable vault name")
	cmd.Flags().BoolVar(&makeDefault, "default", false, "make this the default vault")
	return cmd
}

func newVaultCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "vault",
		Short: "Manage registered vaults",
	}
	cmd.AddCommand(newVaultAddCmd(), newVaultRemoveCmd(), newVaultListCmd(), newVaultUseCmd())
	return cmd
}

func newVaultAddCmd() *cobra.Command {
	var makeDefault bool
	cmd := &cobra.Command{
		Use:   "add <path>",
		Short: "Register an existing vault",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			v, err := vault.Open(args[0])
			if err != nil {
				return err
			}
			c, err := cfg.Load()
			if err != nil {
				return err
			}
			added, err := c.AddVault(v.Path)
			if err != nil {
				return err
			}
			if makeDefault || c.DefaultVault == "" {
				if err := c.SetDefault(v.Path); err != nil {
					return err
				}
			}
			isDefault := pathEqual(c.DefaultVault, v.Path)
			if err := c.Save(); err != nil {
				return err
			}
			if jsonOutput {
				return ui.JSON(os.Stdout, map[string]any{"path": v.Path, "name": v.Name(), "added": added, "default": isDefault})
			}
			if added {
				ui.Successf("registered vault %s at %s", v.Name(), v.Path)
			} else {
				ui.Noticef("vault already registered: %s", v.Path)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&makeDefault, "default", false, "make this the default vault")
	return cmd
}

func newVaultRemoveCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "remove <path|name>",
		Short: "Unregister a vault (does not delete its files)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cfg.Load()
			if err != nil {
				return err
			}
			path, err := resolveConfigVault(c, args[0])
			if err != nil {
				return err
			}
			removed, ok, err := c.RemoveVault(path)
			if err != nil {
				return err
			}
			if !ok {
				return fmt.Errorf("vault %s is not registered", path)
			}
			if err := c.Save(); err != nil {
				return err
			}
			if jsonOutput {
				return ui.JSON(os.Stdout, map[string]any{"removed": removed, "default": c.DefaultVault})
			}
			ui.Successf("unregistered vault %s (files were not deleted)", removed)
			return nil
		},
	}
}

type sizeRow struct {
	Name    string `json:"name"`
	ID      string `json:"id"`
	Path    string `json:"path"`
	Blobs   int    `json:"blobs"`
	Size    int64  `json:"size"`
	Default bool   `json:"default"`
	Status  string `json:"status"`
}

func newVaultListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List registered vaults",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cfg.Load()
			if err != nil {
				return err
			}
			rows := make([]sizeRow, 0, len(c.Vaults))
			for _, path := range c.Vaults {
				row := sizeRow{Name: filepath.Base(path), Path: path, Default: pathEqual(path, c.DefaultVault), Status: "ok"}
				v, err := vault.Open(path)
				if err != nil {
					row.Status = "unavailable"
					rows = append(rows, row)
					continue
				}
				row.Name = v.Name()
				row.ID = v.Config.ID
				row.Path = v.Path
				entries, scanErrs := v.ScanEntries()
				if len(scanErrs) > 0 {
					row.Status = "warnings"
				}
				for _, e := range entries {
					row.Blobs++
					row.Size += e.Size
				}
				rows = append(rows, row)
			}
			if jsonOutput {
				return ui.JSON(os.Stdout, rows)
			}
			table := make([][]string, 0, len(rows))
			for _, row := range rows {
				mark := ""
				if row.Default {
					mark = "*"
				}
				table = append(table, []string{
					mark, row.Name, row.ID, row.Path,
					fmt.Sprintf("%d", row.Blobs), ui.HumanSize(row.Size), row.Status,
				})
			}
			ui.Table([]string{"", "NAME", "ID", "PATH", "BLOBS", "SIZE", "STATUS"}, table)
			return nil
		},
	}
}

func newVaultUseCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "use <path|name>",
		Short: "Set the default vault",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cfg.Load()
			if err != nil {
				return err
			}
			path, err := resolveConfigVault(c, args[0])
			if err != nil {
				return err
			}
			if err := c.SetDefault(path); err != nil {
				return err
			}
			if err := c.Save(); err != nil {
				return err
			}
			if jsonOutput {
				return ui.JSON(os.Stdout, map[string]string{"default": path})
			}
			ui.Successf("default vault: %s", path)
			return nil
		},
	}
}

func resolveConfigVault(c *cfg.Config, ref string) (string, error) {
	if p, ok := c.FindByPathOrName(ref); ok {
		return p, nil
	}
	for _, p := range c.Vaults {
		v, err := vault.Open(p)
		if err != nil {
			continue
		}
		if v.Name() == ref || v.Config.ID == ref {
			return p, nil
		}
	}
	return "", fmt.Errorf("vault %q is not registered; use `data vault add %s`", ref, ref)
}

func unmanagedRootEntries(path string) (int, error) {
	items, err := os.ReadDir(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	count := 0
	for _, item := range items {
		if item.Name() != vault.MetaDir {
			count++
		}
	}
	return count, nil
}

func pluralY(n int) string {
	if n == 1 {
		return "y"
	}
	return "ies"
}

package cli

import (
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	cfg "github.com/Zik42/data-manager/internal/config"
	"github.com/Zik42/data-manager/internal/ui"
	"github.com/Zik42/data-manager/internal/vault"
)

func newMigrateCmd() *cobra.Command {
	var (
		dryRun   bool
		yes      bool
		vaultRef string
	)
	cmd := &cobra.Command{
		Use:   "migrate [--vault VAULT] [--dry-run] [--yes]",
		Short: "Migrate v1 vaults to the wrapper-based v2 format",
		Long:  "Wrap every v1 file/directory blob into <uuid>/<name>, replace hashes and tree manifests with minimal metadata, and switch the vault to format 2. A metadata backup is written to .meta/v1-backup-<timestamp>. Make a vault backup before the first run.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := cfg.Load()
			if err != nil {
				return err
			}
			paths := c.Vaults
			if vaultRef != "" {
				p, ok := c.FindByPathOrName(vaultRef)
				if !ok {
					p, err = cfg.Canonical(vaultRef)
					if err != nil {
						return err
					}
				}
				paths = []string{p}
			}
			if len(paths) == 0 {
				return errors.New("no vaults registered")
			}
			if !dryRun {
				ok, err := ui.Confirm("Migrate registered vaults to format 2? This rewrites the on-disk layout.", yes)
				if err != nil {
					return err
				}
				if !ok {
					ui.Noticef("cancelled")
					return nil
				}
			}
			var reports []*vault.MigrationReport
			var failures []string
			var warnings []string
			for _, p := range paths {
				if _, err := os.Stat(p); err != nil {
					warnings = append(warnings, fmt.Sprintf("%s: %v", p, err))
					continue
				}
				rep, err := vault.MigrateVault(p, dryRun)
				if err != nil {
					failures = append(failures, fmt.Sprintf("%s: %v", p, err))
					continue
				}
				reports = append(reports, rep)
			}
			if jsonOutput {
				if err := ui.JSON(os.Stdout, map[string]any{"reports": reports, "failures": failures, "warnings": warnings}); err != nil {
					return err
				}
			} else {
				for _, rep := range reports {
					ui.Successf("%s: %d blobs, %d trash entries", rep.Vault, rep.Blobs, rep.Trash)
					if rep.Backup != "" {
						ui.Noticef("backup: %s", rep.Backup)
					}
					for _, action := range rep.Actions {
						fmt.Println("  " + action)
					}
				}
				for _, warning := range warnings {
					ui.Warnf("%s", warning)
				}
				for _, failure := range failures {
					ui.Warnf("%s", failure)
				}
			}
			if len(failures) > 0 {
				return exitWith(2, fmt.Errorf("%d vault(s) could not be migrated", len(failures)))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show what would be migrated")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	cmd.Flags().StringVar(&vaultRef, "vault", "", "migrate only one vault (path or name)")
	return cmd
}

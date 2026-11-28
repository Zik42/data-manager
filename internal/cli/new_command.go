package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/Zik42/data-manager/internal/ui"
	"github.com/Zik42/data-manager/internal/vault"
)

type newOutput struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Size  int64  `json:"size"`
	Vault string `json:"vault"`
	Path  string `json:"path"`
}

func newNewCmd() *cobra.Command {
	var (
		dir      bool
		tags     []string
		note     string
		vaultRef string
	)
	cmd := &cobra.Command{
		Use:   "new",
		Short: "Create a new empty blob named after its id",
		Long:  "Create an empty file or directory blob. The display name is the same UUID as the blob id, so `data get <id>` returns vault/<id> and export uses the UUID as its filename.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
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
			kind := vault.KindFile
			if dir {
				kind = vault.KindDir
			}
			res, err := target.NewEmpty(kind, tags, note)
			if err != nil {
				return err
			}
			for _, warning := range res.Warnings {
				ui.Warnf("%s", warning)
			}
			out := newOutput{
				ID:    res.Entry.ID,
				Name:  res.Entry.Name,
				Kind:  string(res.Entry.Kind),
				Size:  res.Entry.Size,
				Vault: res.Vault.Path,
				Path:  res.Vault.DataPath(res.Entry.ID),
			}
			if jsonOutput {
				return ui.JSON(os.Stdout, out)
			}
			fmt.Println(out.ID)
			if !quiet {
				ui.Successf("created empty %s blob %s (name = id)", out.Kind, out.ID)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&dir, "dir", false, "create an empty directory blob instead of a file")
	cmd.Flags().StringArrayVarP(&tags, "tag", "t", nil, "tag to attach (repeatable)")
	cmd.Flags().StringVarP(&note, "note", "m", "", "note to attach")
	cmd.Flags().StringVar(&vaultRef, "vault", "", "create in a specific vault")
	return cmd
}

package cli

import (
	"errors"
	"fmt"
	"os"
	"runtime"

	"github.com/spf13/cobra"

	"github.com/Zik42/data-manager/internal/tui"
	"github.com/Zik42/data-manager/internal/ui"
)

var (
	buildVersion = "dev"
	buildCommit  = "none"
	buildDate    = "unknown"

	jsonOutput  bool
	quiet       bool
	noColor     bool
	interactive bool
)

type exitError struct {
	code int
	err  error
}

func (e *exitError) Error() string {
	if e.err == nil {
		return ""
	}
	return e.err.Error()
}

func (e *exitError) Unwrap() error { return e.err }

func exitWith(code int, err error) error {
	return &exitError{code: code, err: err}
}

func Execute(version, commit, date string) int {
	buildVersion, buildCommit, buildDate = version, commit, date
	root := newRootCmd()
	if err := root.Execute(); err != nil {
		var ee *exitError
		if errors.As(err, &ee) {
			if ee.err != nil {
				ui.Errorf("%v", ee.err)
			}
			return ee.code
		}
		ui.Errorf("%v", err)
		return 1
	}
	return 0
}

func newRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:           "data",
		Short:         "Manage UUID-addressed data vaults",
		Long:          "data is a small CLI data manager. It stores files and directory trees as UUID-named blobs in one or more vaults.",
		Version:       buildVersion,
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		PersistentPreRun: func(cmd *cobra.Command, args []string) {
			ui.SetColor(!noColor)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if !interactive {
				return cmd.Help()
			}
			if jsonOutput {
				return errors.New("--json cannot be used with --interactive")
			}
			rt, err := loadRuntime(false)
			if err != nil {
				return err
			}
			if len(rt.vaults) == 0 {
				return errors.New("no usable vaults; run `data init` or `data vault add <path>`")
			}
			return tui.Run(tui.Backend{
				Cfg:     rt.cfg,
				Vaults:  rt.vaults,
				Default: rt.def,
			}, ui.ColorEnabled())
		},
	}
	root.PersistentFlags().BoolVar(&jsonOutput, "json", false, "machine-readable JSON output")
	root.PersistentFlags().BoolVar(&quiet, "quiet", false, "suppress human-readable progress/summary output")
	root.PersistentFlags().BoolVar(&noColor, "no-color", false, "disable colors")
	root.PersistentFlags().BoolVarP(&interactive, "interactive", "i", false, "open the interactive dashboard")

	root.AddCommand(
		newInitCmd(),
		newNewCmd(),
		newImportCmd(),
		newGetCmd(),
		newViewCmd(),
		newOpenCmd(),
		newListCmd(),
		newShowCmd(),
		newCatCmd(),
		newExportCmd(),
		newRenameCmd(),
		newFindCmd(),
		newTagCmd(),
		newRmCmd(),
		newRestoreCmd(),
		newRehashCmd(),
		newVaultCmd(),
		newMergeCmd(),
		newDoctorCmd(),
		newGCCmd(),
		newDedupeCmd(),
		newStatsCmd(),
		newRecentCmd(),
		newPickCmd(),
		newVersionCmd(),
		newCompletionCmd(),
	)
	return root
}

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print version information",
		RunE: func(cmd *cobra.Command, args []string) error {
			if jsonOutput {
				return ui.JSON(os.Stdout, map[string]string{
					"version": buildVersion,
					"commit":  buildCommit,
					"date":    buildDate,
					"go":      runtime.Version(),
					"os":      runtime.GOOS,
					"arch":    runtime.GOARCH,
				})
			}
			fmt.Printf("data %s\ncommit: %s\nbuilt:  %s\ngo:     %s\n", buildVersion, buildCommit, buildDate, runtime.Version())
			return nil
		},
	}
}

func newCompletionCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:       "completion [bash|zsh|fish|powershell]",
		Short:     "Generate shell completion scripts",
		Args:      cobra.ExactArgs(1),
		ValidArgs: []string{"bash", "zsh", "fish", "powershell"},
		RunE: func(cmd *cobra.Command, args []string) error {
			switch args[0] {
			case "bash":
				return cmd.Root().GenBashCompletionV2(os.Stdout, true)
			case "zsh":
				return cmd.Root().GenZshCompletion(os.Stdout)
			case "fish":
				return cmd.Root().GenFishCompletion(os.Stdout, true)
			case "powershell":
				return cmd.Root().GenPowerShellCompletionWithDesc(os.Stdout)
			default:
				return fmt.Errorf("unsupported shell %q", args[0])
			}
		},
	}
	return cmd
}

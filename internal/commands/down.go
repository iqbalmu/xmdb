package commands

import (
	"context"
	"fmt"
	"strings"

	"github.com/AlecAivazis/survey/v2"
	"github.com/fatih/color"
	"github.com/iqbalmu/xmdb/internal/project"
	"github.com/iqbalmu/xmdb/internal/service"
	"github.com/spf13/cobra"
)

var (
	downFile   string
	downRemove bool
	downForce  bool
)

var downCmd = &cobra.Command{
	Use:   "down",
	Short: "Stop (or remove) all databases defined in xmdb.yaml",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return runDown()
	},
}

func init() {
	downCmd.Flags().StringVarP(&downFile, "file", "f", "", "Path to xmdb.yaml (default: search current and parent directories)")
	downCmd.Flags().BoolVar(&downRemove, "remove", false, "Also remove containers, data volumes, and state")
	downCmd.Flags().BoolVarP(&downForce, "yes", "y", false, "Skip confirmation prompt when using --remove")
}

func runDown() error {
	manifestPath, err := resolveManifestFlag(downFile)
	if err != nil {
		return err
	}

	if downRemove && !downForce {
		targets, terr := manifestInstanceNames(manifestPath)
		if terr != nil {
			return terr
		}
		var confirm bool
		prompt := &survey.Confirm{
			Message: color.RedString("WARNING: This will permanently remove the containers and volumes of %s:\n  %s\nContinue?", manifestPath, strings.Join(targets, ", ")),
			Default: false,
		}
		if err := survey.AskOne(prompt, &confirm); err != nil {
			return err
		}
		if !confirm {
			color.Yellow("Cancelled")
			return nil
		}
	}

	actionLabel := "Stopping"
	if downRemove {
		actionLabel = "Removing"
	}
	color.Cyan("\n%s project databases from %s...\n", actionLabel, manifestPath)

	var results []service.DownResult
	err = runWithProgress(context.Background(), cliProgressOpts{Verbose: verboseMode}, func(pCtx context.Context) error {
		var e error
		results, e = service.DownProject(pCtx, runtimeMode, manifestPath, service.DownOptions{
			Remove: downRemove,
		}, nil)
		return e
	})
	if err != nil {
		return err
	}

	for _, r := range results {
		color.Green("  [%s] %s: %s", r.Key, r.InstanceName, r.Action)
	}
	fmt.Println()
	return nil
}

// manifestInstanceNames lists the instance names a manifest resolves to, so
// the --remove confirmation shows exactly which databases will be destroyed.
func manifestInstanceNames(manifestPath string) ([]string, error) {
	manifest, _, err := project.Load(manifestPath)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(manifest.Databases))
	for _, key := range manifest.SortedKeys() {
		names = append(names, manifest.ResolveInstanceName(key))
	}
	return names, nil
}

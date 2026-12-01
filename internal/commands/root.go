package commands

import (
	"runtime/debug"
	"strings"

	"github.com/iqbalmu/xmdb/internal/commands/provider"
	"github.com/iqbalmu/xmdb/internal/commands/table"
	"github.com/spf13/cobra"
)

var (
	// Version is stamped at link time by goreleaser and the Dockerfile
	// (-ldflags -X ...commands.Version=x.y.z). Unset builds fall back to
	// the module version stamped by `go install`, or "dev".
	Version = "dev"

	runtimeMode string
	verboseMode bool
)

var rootCmd = &cobra.Command{
	Use:           "xmdb",
	Short:         "Database Management CLI for Development",
	SilenceUsage:  true,
	SilenceErrors: true,
	Long: `xmdb is a powerful CLI tool for managing development databases.
It supports PostgreSQL, MySQL, MariaDB, Redis, Valkey, and MongoDB with easy container management.`,
	Run: func(cmd *cobra.Command, args []string) {
		runWizard()
	},
}

func Execute() error {
	return rootCmd.Execute()
}

// versionFromBuildInfo reads the version stamped into the binary: the
// module version for `go install pkg@version` builds, or a VCS pseudo-version
// (base-timestamp-commit+dirty) when built from a git checkout. Falls back
// to "dev" when neither is available.
func versionFromBuildInfo() string {
	bi, ok := debug.ReadBuildInfo()
	if !ok || bi.Main.Version == "" || bi.Main.Version == "(devel)" {
		return "dev"
	}
	return strings.TrimPrefix(bi.Main.Version, "v")
}

func init() {
	if Version == "dev" {
		Version = versionFromBuildInfo()
	}
	rootCmd.PersistentFlags().StringVar(&runtimeMode, "runtime", "auto", "Container daemon to connect to (auto, docker, podman)")
	// No -v shorthand: create and clone have used -v for --version since
	// the beginning, and a root-level shorthand would panic on flag merge.
	rootCmd.PersistentFlags().BoolVar(&verboseMode, "verbose", false, "Show detailed progress logs (Docker layers, restore/seed output)")
	rootCmd.AddCommand(versionCmd)
	rootCmd.AddCommand(statusCmd)
	rootCmd.AddCommand(configCmd)
	rootCmd.AddCommand(createCmd)
	rootCmd.AddCommand(cloneCmd)
	rootCmd.AddCommand(listCmd)
	rootCmd.AddCommand(startCmd)
	rootCmd.AddCommand(stopCmd)
	rootCmd.AddCommand(removeCmd)
	rootCmd.AddCommand(infoCmd)
	rootCmd.AddCommand(logsCmd)
	rootCmd.AddCommand(backupCmd)
	rootCmd.AddCommand(restoreCmd)
	rootCmd.AddCommand(snapshotCmd)
	rootCmd.AddCommand(initCmd)
	rootCmd.AddCommand(upCmd)
	rootCmd.AddCommand(downCmd)
	rootCmd.AddCommand(envCmd)
	rootCmd.AddCommand(runCmd)
	rootCmd.AddCommand(renameCmd)
	rootCmd.AddCommand(moveCmd)
	rootCmd.AddCommand(provider.Cmd)
	rootCmd.AddCommand(table.Cmd)
	rootCmd.AddCommand(execCmd)
	rootCmd.AddCommand(shellCmd)
	rootCmd.AddCommand(resetCmd)
	rootCmd.AddCommand(connectCmd)
	rootCmd.AddCommand(doctorCmd)
	rootCmd.AddCommand(updateCmd)
}

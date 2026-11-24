package commands

import (
	"github.com/iqbalmu/xmdb/internal/commands/provider"
	"github.com/iqbalmu/xmdb/internal/commands/table"
	"github.com/spf13/cobra"
)

var (
	Version     = "1.0.0"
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

func init() {
	rootCmd.PersistentFlags().StringVar(&runtimeMode, "runtime", "auto", "Container daemon to connect to (auto, docker, podman)")
	rootCmd.PersistentFlags().BoolVarP(&verboseMode, "verbose", "v", false, "Show detailed progress logs (Docker layers, restore/seed output)")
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

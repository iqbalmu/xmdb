package main

import (
	"fmt"
	"os"

	"github.com/iqbalmu/xmdb/internal/apperrors"
	"github.com/iqbalmu/xmdb/internal/commands"
)

func main() {
	if err := commands.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(apperrors.ExitCode(err))
	}
}

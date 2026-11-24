package commands

import (
	"github.com/iqbalmu/xmdb/internal/tui"
)

// runWizard launches the interactive split-pane TUI dashboard when `xmdb` is
// invoked with no arguments.
func runWizard() {
	tui.RunDashboard(runtimeMode, runShell)
}

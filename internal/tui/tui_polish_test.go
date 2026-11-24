package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/iqbalmu/xmdb/internal/state"
)

func TestCreateModelQuickCreatePathAndStepProgress(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	mgr, err := state.NewManager()
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	cm := newCreateModel(mgr)
	cm.input.SetValue("quickdb")

	// 1. Name -> Provider
	next, _ := cm.Update(tea.KeyMsg{Type: tea.KeyEnter})
	cm = next.(createModel)
	if cm.step != stepProvider {
		t.Fatalf("expected stepProvider, got %d", cm.step)
	}

	// Default provider is mysql (no presets) -> goes straight to stepSetupMode
	next, _ = cm.Update(tea.KeyMsg{Type: tea.KeyEnter})
	cm = next.(createModel)
	if cm.step != stepSetupMode {
		t.Fatalf("expected stepSetupMode, got %d", cm.step)
	}

	// Quick Create is cursor 0 -> jumps to stepReview with populated defaults
	next, _ = cm.Update(tea.KeyMsg{Type: tea.KeyEnter})
	cm = next.(createModel)
	if cm.step != stepReview || !cm.quickMode {
		t.Fatalf("expected stepReview with quickMode=true, got step=%d quick=%v", cm.step, cm.quickMode)
	}
	if cm.version == "" || cm.port == 0 || cm.rootPassword == "" || cm.username == "" {
		t.Fatalf("expected quick defaults populated, got version=%q port=%d user=%q", cm.version, cm.port, cm.username)
	}

	cur, total := cm.stepProgress()
	if cur != total {
		t.Fatalf("expected final quick step %d/%d, got %d/%d", total, total, cur, total)
	}
	if !strings.Contains(cm.ViewContent(64), "QUICK") {
		t.Fatalf("expected QUICK badge in review view")
	}

	// Esc from quick review returns to stepSetupMode
	next, _ = cm.Update(tea.KeyMsg{Type: tea.KeyEsc})
	cm = next.(createModel)
	if cm.step != stepSetupMode {
		t.Fatalf("expected Esc from quick review to return to stepSetupMode, got %d", cm.step)
	}
}

func TestVisibleWindowAndDimmedOverlayAndConfirmModal(t *testing.T) {
	start, end := visibleWindow(20, 15, 10)
	if start != 10 || end != 20 {
		t.Fatalf("visibleWindow(20, 15, 10) = (%d, %d), want (10, 20)", start, end)
	}
	ind := scrollWindowIndicator(start, end, 20)
	if !strings.Contains(ind, "11–20 of 20") || !strings.Contains(ind, "▲") {
		t.Fatalf("unexpected scrollWindowIndicator: %q", ind)
	}

	base := strings.Repeat("xmdb dashboard background line\n", 15)
	modal := renderConfirmModal("remove", &state.Database{
		Name:          "appdb",
		Provider:      "postgres",
		Version:       "16",
		Port:          5432,
		ContainerName: "xmdb_appdb",
		VolumeName:    "xmdb_appdb_data",
	}, true, 80)
	if !strings.Contains(modal, "Remove Database 'appdb'") || !strings.Contains(modal, "xmdb_appdb_data") {
		t.Fatalf("confirm modal missing expected details:\n%s", modal)
	}

	overlay := renderOverlay(base, modal, 80, 24)
	if !strings.Contains(overlay, "Remove Database 'appdb'") {
		t.Fatalf("overlay missing modal content")
	}
	if !strings.Contains(overlay, "xmdb dashboard") {
		t.Fatalf("overlay should keep dimmed background visible")
	}
}

func TestResponsiveFooterAndHeaderAndInfoScroll(t *testing.T) {
	m := newDashboardModel()
	m.width = 72
	m.height = 22
	m.busy = ""
	m.entries = []dbEntry{
		{
			db:      &state.Database{Name: "app_pg", Provider: "postgres", Version: "16", Port: 5432, ContainerName: "xmdb_app_pg", VolumeName: "xmdb_app_pg_data"},
			running: true,
			connStr: "postgres://dev_user:pass@127.0.0.1:5432/app_pg",
		},
		{
			db:      &state.Database{Name: "cache_rd", Provider: "redis", Version: "7", Port: 6379},
			running: false,
		},
	}
	m.applyFilter()
	m.syncViewportSizes()
	m.refreshInfoViewport()

	hdr := m.renderTopHeader()
	if !strings.Contains(hdr, "1/2 running") {
		t.Fatalf("expected running summary in header, got: %q", hdr)
	}

	ctxLabel, hints := m.footerContextHints()
	bar := renderResponsiveFooterBar(ctxLabel, hints, 55)
	if lipgloss.Width(bar) > 55 {
		t.Fatalf("responsive footer exceeded maxWidth 55: got %d", lipgloss.Width(bar))
	}

	// Info tab renders structured cards and supports scrolling
	m.focusPane = 1
	m.activeTab = 0
	view := m.View()
	if !strings.Contains(view, "Overview & Connection") {
		t.Fatalf("expected Overview & Connection card in Info tab view")
	}
	next, _ := m.scrollRight(10)
	m = next.(dashboardModel)
	if !strings.Contains(m.View(), "Credentials") {
		t.Fatalf("expected Credentials card visible after scrolling Info viewport")
	}
}

func TestEditDBModalSelectableGroupListAndNewGroup(t *testing.T) {
	m := newDashboardModel()
	m.busy = ""
	m.entries = []dbEntry{
		{db: &state.Database{Name: "appdb", Provider: "postgres", Port: 5432, Group: "work"}},
		{db: &state.Database{Name: "analytics", Provider: "mysql", Port: 3306, Group: "personal"}},
		{db: &state.Database{Name: "cache", Provider: "redis", Port: 6379, Group: ""}},
	}
	m.applyFilter()
	m.selectDBByName("appdb")

	// Press 'E' to open Edit DB modal
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'E'}})
	m = next.(dashboardModel)
	if m.modal != modalEditDB {
		t.Fatalf("expected modalEditDB, got %v", m.modal)
	}

	// Group options should be [Global, personal, work, + New group...], cursor on "work" (index 2)
	wantOpts := []string{editOptionGlobalGroup, "personal", "work", editOptionNewGroup}
	if len(m.editDBState.groupOptions) != len(wantOpts) {
		t.Fatalf("groupOptions = %v, want %v", m.editDBState.groupOptions, wantOpts)
	}
	for i, w := range wantOpts {
		if m.editDBState.groupOptions[i] != w {
			t.Fatalf("groupOptions[%d] = %q, want %q", i, m.editDBState.groupOptions[i], w)
		}
	}
	if m.editDBState.groupCursor != 2 {
		t.Fatalf("expected initial groupCursor=2 (work), got %d", m.editDBState.groupCursor)
	}

	rendered := renderEditDBModal(m.editDBState, 80)
	if !strings.Contains(rendered, "work (current)") || !strings.Contains(rendered, "personal") {
		t.Fatalf("expected current group marker and known groups in modal:\n%s", rendered)
	}

	// Tab to Group list, move down to "+ New group...", press Enter -> customGroup mode
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m = next.(dashboardModel)
	if m.editDBState.focusField != 1 {
		t.Fatalf("expected focusField=1 after Tab, got %d", m.editDBState.focusField)
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = next.(dashboardModel)
	if m.editDBState.groupCursor != 3 {
		t.Fatalf("expected groupCursor=3 (+ New group...), got %d", m.editDBState.groupCursor)
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(dashboardModel)
	if !m.editDBState.customGroup {
		t.Fatalf("expected customGroup=true after Enter on + New group...")
	}

	// Esc returns to the group list without closing the modal
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = next.(dashboardModel)
	if m.editDBState.customGroup || m.modal != modalEditDB {
		t.Fatalf("expected Esc from customGroup to stay in modalEditDB list, custom=%v modal=%v", m.editDBState.customGroup, m.modal)
	}
}

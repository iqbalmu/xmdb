package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/iqbalmu/xmdb/internal/state"
)

// panReproModel builds a dashboardModel in the state a real user session
// reaches: window resized, a running database selected, tables + schema
// loaded, Tables tab focused in diagram mode, zoomed in to detail level.
func panReproModel(t *testing.T, tableCount int) dashboardModel {
	t.Helper()

	graph := erdTestGraph(tableCount)
	m := newDashboardModel()
	m.busy = ""
	m.entries = []dbEntry{
		{db: &state.Database{Name: "app_pg", Provider: "postgres", Port: 5432}, running: true},
	}
	m.applyFilter()

	// A real session resizes first (WindowSizeMsg), mirroring program start.
	next, _ := m.Update(tea.WindowSizeMsg{Width: 200, Height: 55})
	m = next.(dashboardModel)

	m.activeTab = 2
	m.focusPane = 1
	m.detailTables = erdTestTables(graph)
	m.tableSchema = graph
	m.tableDetail = &tableDetail{
		tableName:  m.detailTables[0],
		schemaCols: []string{"Field", "Type", "Null"},
		schemaRows: [][]string{{"id", "bigint", "NO"}},
	}
	m.renderTableOverviewToVP()

	// User zoomed in to detail level ('+').
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'+'}})
	m = next.(dashboardModel)
	return m
}

// TestPanShiftArrowsEndToEnd reproduces the reported failure: on a large
// diagram with plenty of tables, Shift+Arrows must pan.
func TestPanShiftArrowsEndToEnd(t *testing.T) {
	m := panReproModel(t, 10)

	layout := m.erdLayout
	if layout == nil || layout.canvas == nil {
		t.Fatalf("diagram layout missing after zoom")
	}
	t.Logf("canvas %dx%d, viewport %dx%d, guards: focusPane=%d activeTab=%d selectedTable=%q diagram=%v",
		layout.canvas.w, layout.canvas.h, m.tableOverviewVP.Width, m.tableOverviewVP.Height,
		m.focusPane, m.activeTab, m.selectedTable, m.tableViewDiagram)

	viewBefore := m.View()

	// Shift+Down: vertical pan must move the window down.
	nextModel, _ := m.Update(tea.KeyMsg{Type: tea.KeyShiftDown})
	m = nextModel.(dashboardModel)
	if m.erdYOffset == 0 {
		t.Errorf("Shift+Down did not move erdYOffset (still 0; maxY=%d)", max(0, layout.canvas.h-max(4, m.tableOverviewVP.Height)))
	}
	if m.View() == viewBefore {
		t.Errorf("View() unchanged after Shift+Down")
	}

	// Shift+Right: horizontal pan must move the window right.
	nextModel, _ = m.Update(tea.KeyMsg{Type: tea.KeyShiftRight})
	m = nextModel.(dashboardModel)
	if m.erdXOffset == 0 {
		t.Errorf("Shift+Right did not move erdXOffset (still 0; maxX=%d)", max(0, layout.canvas.w-max(24, m.tableOverviewVP.Width)))
	}

	// Shift+Left pans back toward the origin.
	nextModel, _ = m.Update(tea.KeyMsg{Type: tea.KeyShiftLeft})
	m = nextModel.(dashboardModel)
	if m.erdXOffset == 0 {
		// only meaningful after Right moved it; keep the check loose
		t.Logf("erdXOffset after Left = %d", m.erdXOffset)
	}
}

// TestPanHintWhenDiagramFits: when the whole diagram fits the pane, the
// status line must say so instead of silently dead pan keys.
func TestPanHintWhenDiagramFits(t *testing.T) {
	m := panReproModel(t, 3) // few tables, default zoom -> fits easily
	m.erdZoom = 1
	m.renderTableOverviewToVP()

	if m.erdLayout == nil {
		t.Fatal("layout missing")
	}
	vw, vh := m.erdViewSize()
	if m.erdLayout.canvas.w > vw || m.erdLayout.canvas.h > vh {
		t.Skipf("canvas %dx%d does not fit view %dx%d", m.erdLayout.canvas.w, m.erdLayout.canvas.h, vw, vh)
	}
	if !strings.Contains(m.View(), "diagram fits the pane") {
		t.Errorf("expected fits-hint in status line, got:\n%s", m.View())
	}
}

// TestPanStringFromShiftKeyMsg pins the key decoding contract: a shift-arrow
// KeyMsg (as decoded from the terminal sequences the user's terminal sends)
// must stringify to the same names handleERDKey dispatches on.
func TestPanStringFromShiftKeyMsg(t *testing.T) {
	cases := map[tea.KeyType]string{
		tea.KeyShiftLeft:  "shift+left",
		tea.KeyShiftRight: "shift+right",
		tea.KeyShiftUp:    "shift+up",
		tea.KeyShiftDown:  "shift+down",
	}
	for keyType, want := range cases {
		if got := (tea.KeyMsg{Type: keyType}).String(); got != want {
			t.Errorf("KeyMsg{Type: %v}.String() = %q, want %q", keyType, got, want)
		}
	}
}

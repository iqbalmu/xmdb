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

// TestERDPanNotYankedByRefresh reproduces the reported "view berpindah
// sendiri": while panning freely with Shift+Arrows, the 5-second periodic
// refresh (msgDatabasesLoaded → renderTableOverviewToVP) must not snap the
// viewport back to the selected table.
func TestERDPanNotYankedByRefresh(t *testing.T) {
	m := panReproModel(t, 10)

	pan := func(m dashboardModel, key tea.KeyType) dashboardModel {
		next, _ := m.Update(tea.KeyMsg{Type: key})
		return next.(dashboardModel)
	}
	m = pan(m, tea.KeyShiftRight)
	m = pan(m, tea.KeyShiftRight)
	m = pan(m, tea.KeyShiftDown)

	if m.erdFollow {
		t.Fatalf("manual pan must disable auto-follow")
	}
	xAfterPan, yAfterPan := m.erdXOffset, m.erdYOffset
	if xAfterPan == 0 && yAfterPan == 0 {
		t.Fatalf("pan did not move the viewport (offsets 0/0) — test precondition")
	}
	viewAfterPan := m.View()

	// The periodic refresh path: layout rebuild + render, nothing else.
	m.renderTableOverviewToVP()
	if m.erdXOffset != xAfterPan || m.erdYOffset != yAfterPan {
		t.Errorf("refresh moved the viewport: (%d,%d) → (%d,%d)",
			xAfterPan, yAfterPan, m.erdXOffset, m.erdYOffset)
	}
	if m.View() != viewAfterPan {
		t.Errorf("refresh changed the rendered diagram while panning freely")
	}

	// Cursor navigation re-enables follow and centers the selection.
	m = pan(m, tea.KeyDown)
	if !m.erdFollow {
		t.Errorf("cursor navigation must re-enable auto-follow")
	}
	cr := m.erdLayout.cursorRect
	vw, vh := m.erdViewSize()
	if cr.x < m.erdXOffset || cr.x+cr.w > m.erdXOffset+vw ||
		cr.y < m.erdYOffset || cr.y+cr.h > m.erdYOffset+vh {
		t.Errorf("view does not show the selected card after navigation: card %v, window x=%d w=%d y=%d h=%d",
			cr, m.erdXOffset, vw, m.erdYOffset, vh)
	}
}

// TestERDFreePanHintAndReset: while panned freely the status line says so,
// and '0' returns to the default follow state.
func TestERDFreePanHintAndReset(t *testing.T) {
	m := panReproModel(t, 10)

	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyShiftRight})
	m = next.(dashboardModel)
	if !strings.Contains(m.View(), "free pan") {
		t.Errorf("expected free-pan hint in status line after panning")
	}

	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'0'}})
	m = next.(dashboardModel)
	if !m.erdFollow || m.erdXOffset != 0 || m.erdYOffset != 0 {
		t.Errorf("'0' must reset offsets and re-enable follow (follow=%v, offsets %d/%d)",
			m.erdFollow, m.erdXOffset, m.erdYOffset)
	}
	if strings.Contains(m.View(), "free pan") {
		t.Errorf("free-pan hint must disappear after reset")
	}
}

// TestERDSpatialNavigationMatchesGrid pins the fix for "perpindahan tidak
// sesuai urutan tabel yang tampil di diagram": with 10 unordered tables the
// grid is 3 columns wide, so Down must move a full row (same column),
// Right one column, and the ragged last row must clamp, not wrap.
func TestERDSpatialNavigationMatchesGrid(t *testing.T) {
	m := panReproModel(t, 10)
	// tbla..tblj have no relations, so grid order == list order:
	// rows are [a b c / d e f / g h i / j].
	if m.detailTables[0] != "tbla" {
		t.Fatalf("expected tbla first, got %q", m.detailTables[0])
	}

	press := func(m dashboardModel, key tea.KeyType) dashboardModel {
		next, _ := m.Update(tea.KeyMsg{Type: key})
		return next.(dashboardModel)
	}

	m = press(m, tea.KeyDown)
	if got := m.detailTables[m.tableCursor]; got != "tbld" {
		t.Errorf("Down from tbla = %q, want tbld (same column, next row)", got)
	}
	m = press(m, tea.KeyRight)
	if got := m.detailTables[m.tableCursor]; got != "tble" {
		t.Errorf("Right from tbld = %q, want tble (next column)", got)
	}
	m = press(m, tea.KeyDown)
	if got := m.detailTables[m.tableCursor]; got != "tblh" {
		t.Errorf("Down from tble = %q, want tblh (same column, next row)", got)
	}
	// Last row holds only tblj: Down from tblh clamps the column to 0
	// instead of wrapping.
	m = press(m, tea.KeyDown)
	if got := m.detailTables[m.tableCursor]; got != "tblj" {
		t.Errorf("Down from tblh = %q, want tblj (ragged row clamp)", got)
	}
	m = press(m, tea.KeyUp)
	if got := m.detailTables[m.tableCursor]; got != "tblg" {
		t.Errorf("Up from tblj = %q, want tblg (same column, previous row)", got)
	}
	// Left from column 0 stays put and must not disturb the view.
	before := m.View()
	m = press(m, tea.KeyLeft)
	if got := m.detailTables[m.tableCursor]; got != "tblg" {
		t.Errorf("Left at column 0 moved selection to %q, want tblg", got)
	}
	if m.View() != before {
		t.Errorf("blocked move changed the view")
	}
}

// TestERDNavigationFollowsRelationOrder: when relations reorder the grid
// (orderTablesForERD), key navigation must resolve through the drawn grid,
// not the alphabetical list order.
func TestERDNavigationFollowsRelationOrder(t *testing.T) {
	graph := erdTestGraph(3)
	// Relate tbl_a → tbl_b so BFS ordering puts related tables together.
	graph.relations = []tableRelation{
		{fromTable: "tbl_a", fromCol: "id", toTable: "tbl_b", toCol: "id"},
	}

	m := panReproModel(t, 3)
	m.detailTables = erdTestTables(graph) // [tbl_a tbl_b tbl_c]
	m.tableSchema = graph
	m.renderTableOverviewToVP()

	ordered, colsPerRow := erdGridGeometry(m.detailTables, graph)
	if colsPerRow != 2 {
		t.Fatalf("expected 2 columns for 3 tables, got %d", colsPerRow)
	}
	// The drawn grid places cards row-major in `ordered`.
	m.erdMoveCursor(0, 1)
	got := m.detailTables[m.tableCursor]
	if got != ordered[2] {
		t.Errorf("Down landed on %q, want %q (grid slot below the first card)", got, ordered[2])
	}
}

package tui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/iqbalmu/xmdb/internal/state"
)

func TestSavedQueriesCRUDAndFilter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "queries.json")

	var list []SavedQuery
	list = upsertSavedQuery(list, SavedQuery{Name: "users", Provider: "postgres", Query: "SELECT * FROM users;"})
	list = upsertSavedQuery(list, SavedQuery{Name: "keys", Provider: "redis", Query: "KEYS *"})
	// Upsert same name+provider replaces existing query
	list = upsertSavedQuery(list, SavedQuery{Name: "users", Provider: "postgres", Query: "SELECT id FROM users LIMIT 10;"})

	if len(list) != 2 {
		t.Fatalf("expected 2 saved queries, got %d", len(list))
	}
	if err := saveSavedQueriesTo(path, list); err != nil {
		t.Fatalf("saveSavedQueriesTo: %v", err)
	}
	loaded := loadSavedQueriesFrom(path)
	if len(loaded) != 2 {
		t.Fatalf("loaded %d queries, want 2", len(loaded))
	}

	pgOnly := filterSavedQueries(loaded, "postgres", "")
	if len(pgOnly) != 1 || !strings.Contains(pgOnly[0].Query, "LIMIT 10") {
		t.Fatalf("unexpected postgres filtered snippets: %+v", pgOnly)
	}

	loaded = deleteSavedQuery(loaded, 0)
	if len(loaded) != 1 {
		t.Fatalf("expected 1 query after delete, got %d", len(loaded))
	}
}

func TestBuildExplainQueryAndSQLHighlight(t *testing.T) {
	pgExplain, err := buildExplainQuery("postgres", "SELECT * FROM users")
	if err != nil || !strings.HasPrefix(pgExplain, "EXPLAIN (ANALYZE, BUFFERS)") {
		t.Errorf("postgres explain = %q, err=%v", pgExplain, err)
	}

	myExplain, err := buildExplainQuery("mariadb", "SELECT 1")
	if err != nil || myExplain != "EXPLAIN SELECT 1" {
		t.Errorf("mariadb explain = %q, err=%v", myExplain, err)
	}

	if _, err := buildExplainQuery("redis", "GET foo"); err == nil {
		t.Errorf("expected error running EXPLAIN on redis")
	}

	hl := highlightSQL("SELECT id, 'alice' FROM users WHERE age > 21 -- filter")
	if !strings.Contains(hl, "SELECT") || !strings.Contains(hl, "alice") || !strings.Contains(hl, "21") {
		t.Errorf("highlightSQL lost tokens: %q", hl)
	}
}

func TestRowJSONAndViewText(t *testing.T) {
	cols := []gridColumn{
		{name: "id", dataType: "bigint", number: numberInt},
		{name: "meta", dataType: "jsonb", json: true},
		{name: "deleted_at", dataType: "timestamptz"},
	}
	row := []any{int64(42), []byte(`{"role":"admin","tags":["a","b"]}`), nil}

	js := rowToJSON(cols, row)
	if !strings.Contains(js, `"id": 42`) || !strings.Contains(js, `"role": "admin"`) || !strings.Contains(js, `"deleted_at": null`) {
		t.Errorf("rowToJSON unexpected:\n%s", js)
	}

	// a text column that merely looks like JSON stays a string
	asText := rowToJSON([]gridColumn{{name: "meta", dataType: "text"}}, []any{`{"a":1}`})
	if !strings.Contains(asText, `"meta": "{`) {
		t.Errorf("expected JSON-looking text to stay a string, got:\n%s", asText)
	}

	view := rowViewText(cols, row)
	if !strings.Contains(view, "id") || !strings.Contains(view, "role") || !strings.Contains(view, "NULL") {
		t.Errorf("rowViewText unexpected:\n%s", view)
	}
}

func TestLiveMetricsCardAndCommandPalette(t *testing.T) {
	card := renderLiveMetricsCard(&dbMetrics{
		CPUPercent:    24.5,
		MemUsage:      128 * 1024 * 1024,
		MemLimit:      1024 * 1024 * 1024,
		MemPercent:    12.5,
		Uptime:        2*time.Hour + 15*time.Minute,
		ActiveConns:   4,
		SnapshotCount: 3,
	})
	for _, want := range []string{"Live Metrics", "24.5%", "128.0 MB", "2h 15m", "Connections:", "Snapshots:"} {
		if !strings.Contains(card, want) {
			t.Errorf("metrics card missing %q:\n%s", want, card)
		}
	}

	// Open Command Palette via Ctrl+P, filter for "doctor", and press Enter
	m := newDashboardModel()
	m.busy = ""
	m.entries = []dbEntry{
		{db: &state.Database{Name: "appdb", Provider: "postgres", Port: 5432}, running: true},
	}
	m.applyFilter()

	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyCtrlP})
	m = next.(dashboardModel)
	if m.modal != modalPalette {
		t.Fatalf("expected modalPalette after Ctrl+P, got %d", m.modal)
	}

	m.paletteState.input.SetValue("doctor")
	m.paletteState.applyFilter()
	if len(m.paletteState.filtered) != 1 || m.paletteState.filtered[0].id != "doctor" {
		t.Fatalf("expected palette filtered to doctor, got %+v", m.paletteState.filtered)
	}

	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(dashboardModel)
	if m.modal != modalDoctor {
		t.Fatalf("expected modalDoctor after selecting doctor in palette, got %d", m.modal)
	}

	// Enter on a data row opens the Row Editor in view mode, on that row
	m.modal = modalNone
	m.focusPane = 1
	m.activeTab = 2
	m.selectedTable = "users"
	m.tableDetail = gridDetail("users",
		[]gridColumn{{name: "id", dataType: "integer", key: "PK"}, {name: "name", dataType: "text"}},
		[][]any{{int64(1), "Alice"}, {int64(2), "Bob"}})
	m.renderTableDetailToVP()
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = next.(dashboardModel)
	if m.explorerRowCursor != 1 {
		t.Fatalf("expected explorerRowCursor=1, got %d", m.explorerRowCursor)
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(dashboardModel)
	if m.modal != modalRowEditor || m.rowEditorState.mode != rowView || !strings.Contains(m.rowEditorState.jsonStr, "Bob") {
		t.Fatalf("expected the Row Editor to show Bob, got modal=%d mode=%d json=%q",
			m.modal, m.rowEditorState.mode, m.rowEditorState.jsonStr)
	}
}

func TestExplorerRowCursorScrollsIntoView(t *testing.T) {
	rows := make([][]any, 12)
	for i := range rows {
		rows[i] = []any{fmt.Sprintf("v%d", i)}
	}
	m := gridModel(t, gridDetail("t", []gridColumn{{name: "a", dataType: "text"}}, rows))
	m.tableDetailVP = viewport.New(40, 5) // header, separator, then 3 visible rows
	m.renderTableDetailToVP()

	// Walk to the last row; the window must scroll so it stays visible.
	for range 11 {
		m = press(m, "down")
	}
	if m.explorerRowCursor != 11 {
		t.Fatalf("expected cursor at last row, got %d", m.explorerRowCursor)
	}
	if m.gridVOffset > 11 || 11 >= m.gridVOffset+3 {
		t.Fatalf("row 11 is outside the window: offset=%d", m.gridVOffset)
	}

	// Walk back to the first row; the window returns to the top.
	for range 11 {
		m = press(m, "up")
	}
	if m.explorerRowCursor != 0 || m.gridVOffset != 0 {
		t.Fatalf("expected cursor 0 at offset 0, got cursor=%d offset=%d", m.explorerRowCursor, m.gridVOffset)
	}
}

package tui

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/iqbalmu/xmdb/internal/providers"
	"github.com/iqbalmu/xmdb/internal/state"
)

// gridDetail builds a loaded SQL page the way fetchGridPage does, so tests can
// drive the grid without a database.
func gridDetail(table string, cols []gridColumn, rows [][]any) *tableDetail {
	d := &tableDetail{
		tableName: table,
		kind:      providers.EngineSQL,
		totalRows: int64(len(rows)),
		pageSize:  defaultExplorerPageSize,
		loadTime:  12 * time.Millisecond,
		cols:      cols,
		rows:      rows,
	}
	d.cells, d.colWidths = buildGridCells(cols, rows)
	d.keyCols = rowKeyColumns(cols)
	return d
}

// gridModel is a dashboard with one running database, the Tables tab focused
// and the given page loaded at 120x40.
func gridModel(t *testing.T, d *tableDetail) dashboardModel {
	t.Helper()
	m := newDashboardModel()
	m.busy = ""
	m.entries = []dbEntry{
		{db: &state.Database{Name: "app_pg", Provider: "postgres", Port: 5432}, running: true},
	}
	m.applyFilter()
	next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m = next.(dashboardModel)
	m.activeTab = 2
	m.focusPane = 1
	m.selectedTable = d.tableName
	m.tableDetail = d
	m.renderTableDetailToVP()
	return m
}

var testKeys = map[string]tea.KeyType{
	"enter":     tea.KeyEnter,
	"esc":       tea.KeyEscape,
	"up":        tea.KeyUp,
	"down":      tea.KeyDown,
	"left":      tea.KeyLeft,
	"right":     tea.KeyRight,
	"tab":       tea.KeyTab,
	"shift+tab": tea.KeyShiftTab,
	"ctrl+n":    tea.KeyCtrlN,
	"ctrl+x":    tea.KeyCtrlX,
	"ctrl+s":    tea.KeyCtrlS,
	"space":     tea.KeySpace,
	"pgup":      tea.KeyPgUp,
	"pgdown":    tea.KeyPgDown,
	"backspace": tea.KeyBackspace,
}

// press feeds key presses to the model in order; the commands they return are
// not run.
func press(m dashboardModel, keys ...string) dashboardModel {
	for _, k := range keys {
		msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		if typ, ok := testKeys[k]; ok {
			msg = tea.KeyMsg{Type: typ}
		}
		next, _ := m.Update(msg)
		m = next.(dashboardModel)
	}
	return m
}

func plain(s string) string {
	return ansi.Strip(s)
}

// orderClause sorts by the chosen column, else by the key so paging stays
// stable. The identifier quoting follows the engine: backticks for
// MySQL/MariaDB and ClickHouse, double quotes for PostgreSQL.
// The column window follows the cell cursor in both directions: scrolling
// right moves the window forward, scrolling left brings columns back.
// pressKey is press with the returned command, needed to assert a write was
// scheduled.
func pressKey(m dashboardModel, key string) (dashboardModel, tea.Cmd) {
	msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)}
	if typ, ok := testKeys[key]; ok {
		msg = tea.KeyMsg{Type: typ}
	}
	next, cmd := m.Update(msg)
	return next.(dashboardModel), cmd
}

func typeInto(m dashboardModel, text string) dashboardModel {
	for _, r := range text {
		m, _ = pressKey(m, string(r))
	}
	return m
}

// Inline editing starts with i on the active cell, keeps grid commands inert
// while typing, and commits every touched cell with a single write.
func TestInlineCellEditLifecycle(t *testing.T) {
	cols := []gridColumn{
		{name: "id", dataType: "integer", key: "PK", number: numberInt},
		{name: "name", dataType: "text"},
		{name: "qty", dataType: "integer", number: numberInt},
	}
	d := gridDetail("items", cols, [][]any{{int64(1), "old", int64(2)}})
	m := gridModel(t, d)
	m = press(m, "right")

	m, cmd := pressKey(m, "i")
	if !m.cellEdit.active || cmd == nil {
		t.Fatalf("i should open the inline editor, active=%v", m.cellEdit.active)
	}
	if m.cellEdit.st.focus != 1 {
		t.Fatalf("focus should be the active column, got %d", m.cellEdit.st.focus)
	}

	// the grid's one-letter commands are typed, not dispatched
	m = typeInto(m, "dnew")
	if m.confirmMode != "" || m.explorerColCursor != 1 {
		t.Errorf("grid commands should be inert while typing, confirm=%q col=%d", m.confirmMode, m.explorerColCursor)
	}
	if got := m.cellEdit.st.fields[1].raw; got != "dnew" {
		t.Errorf("typed text lost: %q", got)
	}
	if !strings.Contains(plain(m.tableDetailVP.View()), "dnew") {
		t.Errorf("typed text not drawn in the active cell: %q", plain(m.tableDetailVP.View()))
	}

	// Tab accepts the field and moves to the next editable column
	m, _ = pressKey(m, "tab")
	if !m.cellEdit.active || m.explorerColCursor != 2 || m.cellEdit.st.focus != 2 {
		t.Fatalf("tab should move to the next cell, active=%v col=%d focus=%d",
			m.cellEdit.active, m.explorerColCursor, m.cellEdit.st.focus)
	}
	m = typeInto(m, "42")
	m, cmd = pressKey(m, "enter")
	if m.cellEdit.active || cmd == nil {
		t.Fatalf("enter should commit and exit, active=%v", m.cellEdit.active)
	}
	st := m.rowEditorState
	if st.fields[1].raw != "dnew" || !st.fields[1].touched || st.fields[2].raw != "42" {
		t.Errorf("both cells should be in one statement: %+v", st.fields)
	}
	if stmt, err := st.statement(); err != nil || !strings.Contains(stmt.display, "UPDATE") ||
		!strings.Contains(stmt.display, "dnew") || !strings.Contains(stmt.display, "42") {
		t.Errorf("statement should carry both cells: %q err=%v", stmt.display, err)
	}
}

func TestInlineCellEditCancelNullAndInvalid(t *testing.T) {
	cols := []gridColumn{
		{name: "id", dataType: "integer", key: "PK", number: numberInt},
		{name: "qty", dataType: "integer", number: numberInt},
		{name: "note", dataType: "text", nullable: true},
	}
	d := gridDetail("items", cols, [][]any{{int64(1), int64(2), nil}})
	m := gridModel(t, d)

	// Esc leaves the loaded row untouched
	m, _ = pressKey(m, "i")
	m = typeInto(m, "99")
	m, _ = pressKey(m, "esc")
	if m.cellEdit.active || d.cells[0][0] != "1" {
		t.Errorf("cancel should leave the row alone, active=%v cell=%q", m.cellEdit.active, d.cells[0][0])
	}

	// Ctrl+N turns a NULL into an editable empty field
	m = press(m, "right", "right")
	m, _ = pressKey(m, "i")
	if !m.cellEdit.st.fields[2].isNull {
		t.Fatal("the note column should start NULL")
	}
	m, _ = pressKey(m, "ctrl+n")
	if m.cellEdit.st.fields[2].isNull {
		t.Error("ctrl+n should clear NULL")
	}
	m = typeInto(m, "hello")
	if got := m.cellEdit.st.fields[2].raw; got != "hello" {
		t.Errorf("typing after NULL toggle lost: %q", got)
	}

	// an invalid number keeps the editor open with its message
	m, _ = pressKey(m, "esc")
	m = press(m, "left")
	m, _ = pressKey(m, "i")
	m = typeInto(m, "abc")
	m, _ = pressKey(m, "enter")
	if !m.cellEdit.active || m.cellEdit.st.errMsg == "" || m.cellEdit.st.saving {
		t.Errorf("invalid value should stay open with an error: active=%v saved=%v msg=%q",
			m.cellEdit.active, m.cellEdit.st.saving, m.cellEdit.st.errMsg)
	}
}

func TestInlineCellEditRejectsUnwritableColumns(t *testing.T) {
	cols := []gridColumn{
		{name: "id", dataType: "integer", key: "PK", generated: true},
		{name: "name", dataType: "text"},
	}
	d := gridDetail("items", cols, [][]any{{int64(1), "x"}})
	m := gridModel(t, d)

	m, _ = pressKey(m, "i")
	if m.cellEdit.active || m.toast == "" {
		t.Errorf("generated column should refuse inline edit, active=%v toast=%q", m.cellEdit.active, m.toast)
	}

	d.readonly = "view: read-only"
	m = press(m, "right")
	m, _ = pressKey(m, "i")
	if m.cellEdit.active || m.toast == "" {
		t.Errorf("read-only table should refuse inline edit, active=%v toast=%q", m.cellEdit.active, m.toast)
	}
}

func TestGridColumnWindowFollowsCursorBothWays(t *testing.T) {
	cols := make([]gridColumn, 8)
	for j := range cols {
		cols[j] = gridColumn{name: fmt.Sprintf("col%d", j)}
	}
	rows := make([][]any, 4)
	for i := range rows {
		rows[i] = make([]any, len(cols))
		for j := range cols {
			rows[i][j] = strings.Repeat(fmt.Sprintf("v%d", j), 6)
		}
	}
	m := gridModel(t, gridDetail("wide", cols, rows))
	next, _ := m.Update(tea.WindowSizeMsg{Width: 60, Height: 20})
	m = next.(dashboardModel)

	cursorWhole := func() bool {
		for k, idx := range m.gridLayout.colIdx {
			if idx == m.explorerColCursor {
				return m.gridLayout.colW[k] >= m.gridWidths(m.tableDetail)[idx]
			}
		}
		return false
	}
	for i := 0; i < 7; i++ {
		m = press(m, "right")
		if !cursorWhole() {
			t.Fatalf("right %d: cursor col %d not whole in window %+v", i+1, m.explorerColCursor, m.gridLayout)
		}
	}
	for i := 0; i < 7; i++ {
		m = press(m, "left")
		if !cursorWhole() {
			t.Fatalf("left %d: cursor col %d not visible in window first=%d cols=%v",
				i+1, m.explorerColCursor, m.gridFirstCol, m.gridLayout.colIdx)
		}
	}

	// '0' is home: both the window and the cursor go back to the first column.
	m = press(m, "right", "right", "0")
	if m.gridFirstCol != 0 || m.explorerColCursor != 0 {
		t.Errorf("0 should reset window and cursor, got first=%d col=%d", m.gridFirstCol, m.explorerColCursor)
	}
}

func TestOrderClauseDialectQuoting(t *testing.T) {
	cols := []gridColumn{{name: `id`, dataType: "integer", key: "PK"}, {name: `we"ird`}}
	d := gridDetail("orders", cols, [][]any{{int64(1), "x"}})

	cases := []struct {
		provider string
		sortCol  string
		want     string
	}{
		{"postgres", "", ` ORDER BY "id"`},
		{"postgres", `we"ird`, ` ORDER BY "we""ird" DESC`},
		{"mysql", "", " ORDER BY `id`"},
		{"mariadb", "", " ORDER BY `id`"},
		{"clickhouse", `we"ird`, " ORDER BY `we\"ird` DESC"},
	}
	for _, tc := range cases {
		d.sortCol, d.sortDesc = tc.sortCol, tc.sortCol != ""
		got := d.orderClause(gridDialectFor(tc.provider))
		if got != tc.want {
			t.Errorf("%s sort %q: got %q, want %q", tc.provider, tc.sortCol, got, tc.want)
		}
	}

	// no sort falls back to the key columns, still quoted per engine
	d.sortCol = ""
	got := d.orderClause(gridDialectFor("clickhouse"))
	if got != " ORDER BY `id`" {
		t.Errorf("clickhouse key order: got %q", got)
	}

	// a keyless table orders by nothing
	keyless := gridDetail("events", []gridColumn{{name: "a"}}, [][]any{{"x"}})
	if got := keyless.orderClause(gridDialectFor("postgres")); got != "" {
		t.Errorf("keyless table should not order, got %q", got)
	}
}

func TestTypeTraits(t *testing.T) {
	cases := []struct {
		provider, dataType string
		want               gridColumn
	}{
		{"postgres", "integer", gridColumn{number: numberInt}},
		{"postgres", "bigint", gridColumn{number: numberInt}},
		{"postgres", "numeric", gridColumn{number: numberDecimal}},
		{"postgres", "double precision", gridColumn{number: numberFloat}},
		{"postgres", "boolean", gridColumn{boolean: true}},
		{"postgres", "jsonb", gridColumn{json: true}},
		{"postgres", "bytea", gridColumn{binary: true}},
		{"postgres", "timestamp with time zone", gridColumn{}},
		{"postgres", "character varying(255)", gridColumn{}},
		{"mysql", "varchar(255)", gridColumn{}},
		{"mysql", "bigint", gridColumn{number: numberInt}},
		{"mysql", "tinyint(1)", gridColumn{number: numberInt}},
		{"mysql", "decimal(10,2)", gridColumn{number: numberDecimal}},
		{"mysql", "double", gridColumn{number: numberFloat}},
		{"mysql", "json", gridColumn{json: true}},
		{"mysql", "longblob", gridColumn{binary: true}},
		{"mysql", "varbinary(16)", gridColumn{binary: true}},
		{"mysql", "geometry", gridColumn{binary: true}},
		{"mysql", "enum('a','b')", gridColumn{}},
		{"mariadb", "int(11)", gridColumn{number: numberInt}},
		{"clickhouse", "UInt64", gridColumn{number: numberInt}},
		{"clickhouse", "Int256", gridColumn{number: numberInt}},
		{"clickhouse", "Nullable(Bool)", gridColumn{boolean: true}},
		{"clickhouse", "Bool", gridColumn{boolean: true}},
		{"clickhouse", "Decimal(12, 2)", gridColumn{number: numberDecimal}},
		{"clickhouse", "Nullable(Float64)", gridColumn{number: numberFloat}},
		{"clickhouse", "JSON", gridColumn{json: true}},
		{"clickhouse", "Nullable(String)", gridColumn{}},
		{"clickhouse", "LowCardinality(Nullable(String))", gridColumn{}},
		{"clickhouse", "Nullable(DateTime64(3, 'UTC'))", gridColumn{}},
		{"clickhouse", "Array(Nullable(String))", gridColumn{}},
	}
	for _, c := range cases {
		if got := typeTraits(c.provider, c.dataType); got != c.want {
			t.Errorf("typeTraits(%q, %q) = %+v, want %+v", c.provider, c.dataType, got, c.want)
		}
	}
}

func TestCellTextAndValueText(t *testing.T) {
	text := gridColumn{dataType: "text"}
	cases := []struct {
		col  gridColumn
		v    any
		cell string
		text string
	}{
		{text, nil, "NULL", ""},
		{text, "NULL", `"NULL"`, "NULL"},
		{text, "", `""`, ""},
		{text, "plain", "plain", "plain"},
		{text, "a\nb\r\nc\td\x1b[31m", "a⏎b␍⏎c⇥d\\x1b[31m", "a\nb\r\nc\td\x1b[31m"},
		{text, "e\u202end", `e\u202end`, "e\u202end"},
		{text, "a\xffb", `a\xffb`, "a\xffb"},
		{text, true, "true", "true"},
		{text, int64(7), "7", "7"},
		{text, 2.5, "2.5", "2.5"},
		{text, time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC), "2024-01-02T03:04:05Z", "2024-01-02T03:04:05Z"},
		{gridColumn{binary: true}, []byte{0, 1, 255}, "<binary 3 B>", "AAH/"},
		{gridColumn{binary: true}, []byte{}, "<binary 0 B>", ""},
	}
	for _, c := range cases {
		if got := cellText(&c.col, c.v); got != c.cell {
			t.Errorf("cellText(%q) = %q, want %q", c.v, got, c.cell)
		}
		if got := valueText(&c.col, c.v); got != c.text {
			t.Errorf("valueText(%q) = %q, want %q", c.v, got, c.text)
		}
	}
}

func TestBuildGridCells(t *testing.T) {
	long := strings.Repeat("x", 60)
	cols := []gridColumn{
		{name: "id", dataType: "integer", key: "PK"},
		{name: "note", dataType: "text"},
		{name: "payload", dataType: "jsonb", json: true},
	}
	rows := [][]any{
		{int64(1), "short", `{"a":1}`},
		{int64(2), long, `{"very":"long","value":"` + strings.Repeat("y", 40) + `"}`},
	}
	cells, widths := buildGridCells(cols, rows)
	// a column is as wide as its header or widest value, capped at 48
	if len(widths) != 3 || widths[0] != 5 || widths[1] != gridMaxColWidth || widths[2] != gridMaxColWidth {
		t.Fatalf("unexpected widths %v", widths)
	}
	if cells[0][2] != `{"a":1}` {
		t.Errorf("short JSON lost its text: %q", cells[0][2])
	}
	if !strings.HasPrefix(cells[1][2], "{… ") || !strings.HasSuffix(cells[1][2], "}") {
		t.Errorf("expected a JSON size marker, got %q", cells[1][2])
	}
	if len(cells[1]) != 3 || cells[1][1] != long {
		t.Errorf("long text should keep its text for the row editor, got %q", cells[1][1])
	}
}

func TestComputeGridLayout(t *testing.T) {
	// two of four columns fit; the marker announces the rest
	lay := computeGridLayout([]int{5, 10, 10, 10}, nil, 0, 4, 34)
	if len(lay.colIdx) != 2 || lay.colIdx[0] != 0 || lay.colIdx[1] != 1 {
		t.Fatalf("expected columns 0 and 1, got %v", lay.colIdx)
	}
	if lay.moreRight != 2 || lay.rightMark != 2 || lay.narrow {
		t.Errorf("unexpected markers: %+v", lay)
	}
	if len(lay.colX) != 2 || lay.colX[0] != 7 || lay.colX[1] != 15 {
		t.Errorf("unexpected column offsets %v", lay.colX)
	}

	// a first column wider than the pane is drawn truncated and keeps the room
	lay = computeGridLayout([]int{60, 5}, nil, 0, 4, 20)
	if !lay.narrow || lay.colW[0] != 13 || lay.colIdx[0] != 0 || lay.moreRight != 1 || lay.rightMark != 0 {
		t.Errorf("expected a truncated first column, got %+v", lay)
	}

	// hidden columns are skipped and counted on both sides
	lay = computeGridLayout([]int{5, 10, 10}, []bool{false, true, false}, 1, 4, 22)
	if lay.first != 2 || len(lay.colIdx) != 1 || lay.colIdx[0] != 2 || lay.moreLeft != 1 || lay.leftMark != 2 {
		t.Errorf("unexpected layout with a hidden column: %+v", lay)
	}

	// room left over shows the next column cut off at the edge, with the
	// marker announcing what is behind it
	peekWidths := []int{5, 10, 60, 60}
	lay = computeGridLayout(peekWidths, nil, 0, 4, 45)
	if !lay.peek || len(lay.colIdx) != 3 || lay.colW[2] != 12 || lay.moreRight != 1 || lay.rightMark != 2 {
		t.Errorf("expected the next column to peek in beside the marker, got %+v", lay)
	}
	if !lay.whole(1, peekWidths) || lay.whole(2, peekWidths) {
		t.Error("only a column drawn at its full width is whole")
	}
	// a last column that is cut off needs no marker
	lay = computeGridLayout([]int{5, 60}, nil, 0, 4, 45)
	if !lay.peek || lay.colW[1] != 30 || lay.moreRight != 0 || lay.rightMark != 0 {
		t.Errorf("expected the last column to peek in without a marker, got %+v", lay)
	}
	// a column that fits is whole, with no marker
	lay = computeGridLayout([]int{5, 30}, nil, 0, 4, 45)
	if lay.peek || lay.rightMark != 0 || lay.moreRight != 0 || !lay.whole(1, []int{5, 30}) {
		t.Errorf("expected two whole columns, got %+v", lay)
	}

	// nothing visible at all
	lay = computeGridLayout([]int{5}, []bool{true}, 0, 4, 20)
	if len(lay.colIdx) != 0 {
		t.Errorf("expected no visible columns, got %v", lay.colIdx)
	}
}

func TestGridRendering(t *testing.T) {
	cols := []gridColumn{
		{name: "id", dataType: "integer", key: "PK"},
		{name: "user_id", dataType: "bigint", key: "FK"},
		{name: "email", dataType: "varchar(255)", key: "UNI"},
		{name: "note", dataType: "text"},
		{name: "flag", dataType: "boolean", boolean: true},
		{name: "blob", dataType: "bytea", binary: true},
	}
	rows := [][]any{
		{int64(1), int64(7), "a@x.io", "line one\nline two", nil, []byte{1, 2}},
		{int64(2), nil, "", nil, true, nil},
	}
	d := gridDetail("users", cols, rows)
	m := gridModel(t, d)
	lines := strings.Split(plain(m.tableDetailVP.View()), "\n")

	// header: name, key markers, and the type when the column has room
	for _, want := range []string{"#", "id", "PK", "user_id", "FK", "email", "U", "note", "text", "blob"} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("header missing %q:\n%s", want, lines[0])
		}
	}
	if strings.Contains(lines[0], "integer") {
		t.Errorf("type should not widen a narrow column:\n%s", lines[0])
	}
	if !strings.Contains(lines[1], "┼") {
		t.Errorf("expected a separator line, got %q", lines[1])
	}
	for _, want := range []string{"1", "7", "a@x.io", "line one⏎line two", "NULL", "<binary 2 B>"} {
		if !strings.Contains(lines[2], want) {
			t.Errorf("row 1 missing %q: %q", want, lines[2])
		}
	}
	// SQL NULL, the string "NULL" and an empty string read differently
	for _, want := range []string{"2", "NULL", `""`} {
		if !strings.Contains(lines[3], want) {
			t.Errorf("row 2 missing %q: %q", want, lines[3])
		}
	}

	// the chosen sort shows on its column
	sorted := gridDetail("users", cols, rows)
	sorted.sortCol, sorted.sortDesc = "email", true
	m = gridModel(t, sorted)
	if header := strings.Split(plain(m.tableDetailVP.View()), "\n")[0]; !strings.Contains(header, "email ▼ U") {
		t.Errorf("expected a sort arrow on the sorted column: %q", header)
	}
}

func TestGridStatusLine(t *testing.T) {
	cols := []gridColumn{{name: "id", key: "PK"}, {name: "name"}, {name: "note"}}
	d := gridDetail("users", cols, [][]any{{int64(1), "a", "x"}, {int64(2), "b", "y"}})
	m := gridModel(t, d)
	next, _ := m.Update(tea.WindowSizeMsg{Width: 200, Height: 50})
	m = next.(dashboardModel)

	status := plain(m.gridStatusLine())
	for _, want := range []string{"users", "rows 1-2 of 2", "3 cols", "50/page", "order by id (key)", "loaded in 12ms"} {
		if !strings.Contains(status, want) {
			t.Errorf("status missing %q: %q", want, status)
		}
	}

	m.gridHidden[m.gridColKey("users", "note")] = true
	m.tableDetail.filter = "id > 1"
	m.tableDetail.sortCol, m.tableDetail.sortDesc = "name", true
	status = plain(m.gridStatusLine())
	for _, want := range []string{"2/3 cols", "WHERE id > 1", "order by name DESC"} {
		if !strings.Contains(status, want) {
			t.Errorf("status missing %q: %q", want, status)
		}
	}

	m.tableDetail.readonly = "view: read-only"
	if status = plain(m.gridStatusLine()); !strings.Contains(status, "view: read-only") {
		t.Errorf("status should name the read-only reason: %q", status)
	}

	// a scrolled column window names the columns on screen, and the notes
	// come before the parts a narrow pane cuts off
	wide := gridDetail("wide", cols, [][]any{{strings.Repeat("a", 30), strings.Repeat("b", 30), strings.Repeat("c", 30)}})
	wide.readonly = "view: read-only"
	m = press(gridModel(t, wide), "right", "right")
	if status = plain(m.gridStatusLine()); !strings.Contains(status, "cols 2-3 of 3") || !strings.Contains(status, "view: read-only") {
		t.Errorf("status should name the column window and the read-only reason: %q", status)
	}

	keyless := gridDetail("events", []gridColumn{{name: "a"}}, [][]any{{"x"}})
	m = gridModel(t, keyless)
	next, _ = m.Update(tea.WindowSizeMsg{Width: 200, Height: 50})
	m = next.(dashboardModel)
	if status = plain(m.gridStatusLine()); !strings.Contains(status, "no key: matches all columns") || !strings.Contains(status, "unordered") {
		t.Errorf("status should explain a table without a key: %q", status)
	}
}

func TestGridCursorKeys(t *testing.T) {
	value := strings.Repeat("v", 15)
	cols := []gridColumn{{name: "c0"}, {name: "c1"}, {name: "c2"}, {name: "c3"}, {name: "c4"}}
	rows := make([][]any, 30)
	for i := range rows {
		rows[i] = []any{value, value, value, value, value}
	}
	m := gridModel(t, gridDetail("wide", cols, rows))
	next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = next.(dashboardModel)

	// arrows move the cell cursor; the column window follows it
	m = press(m, "right")
	if m.explorerColCursor != 1 || m.gridFirstCol != 0 {
		t.Fatalf("expected column 1 in the first window, got col=%d first=%d", m.explorerColCursor, m.gridFirstCol)
	}
	m = press(m, "l")
	if m.explorerColCursor != 2 || m.gridFirstCol != 1 {
		t.Fatalf("expected the window to scroll by one column, got col=%d first=%d", m.explorerColCursor, m.gridFirstCol)
	}
	m = press(m, "left")
	if m.explorerColCursor != 1 || m.gridFirstCol != 1 {
		t.Fatalf("expected the window to stay put while the column fits, got col=%d first=%d", m.explorerColCursor, m.gridFirstCol)
	}
	m = press(m, "0")
	if m.gridFirstCol != 0 {
		t.Fatalf("expected '0' to reset the column window, got first=%d", m.gridFirstCol)
	}

	// rows scroll with the cursor and page with PgUp/PgDn
	m = press(m, "down", "j")
	if m.explorerRowCursor != 2 || m.gridVOffset != 0 {
		t.Fatalf("expected row 2, got row=%d offset=%d", m.explorerRowCursor, m.gridVOffset)
	}
	m = press(m, "pgdown")
	if m.explorerRowCursor != 12 || m.gridVOffset != 3 {
		t.Fatalf("expected a page down to row 12, got row=%d offset=%d", m.explorerRowCursor, m.gridVOffset)
	}
	m = press(m, "k")
	if m.explorerRowCursor != 11 || m.gridVOffset != 3 {
		t.Fatalf("expected the cursor to move up inside the window, got row=%d offset=%d", m.explorerRowCursor, m.gridVOffset)
	}

	// a hidden column is skipped by the cursor
	m = press(m, "up", "up", "up", "up", "up", "up", "up", "up", "up", "up", "up")
	m.gridHidden[m.gridColKey("wide", "c0")] = true
	m = press(m, "left")
	if m.explorerColCursor != 1 {
		t.Fatalf("expected the cursor to stop before the hidden column, got %d", m.explorerColCursor)
	}
	m = press(m, "left", "right")
	if m.explorerColCursor != 2 {
		t.Fatalf("expected the cursor to skip the hidden column, got %d", m.explorerColCursor)
	}
}

func TestGridSortAndPageSizeCycles(t *testing.T) {
	m := gridModel(t, gridDetail("t", []gridColumn{{name: "id", key: "PK"}, {name: "name"}}, [][]any{{int64(1), "a"}}))

	m = press(m, "o")
	if m.explorerOpts.SortCol != "id" || m.explorerOpts.SortDesc {
		t.Fatalf("expected ascending sort on the focused column, got %+v", m.explorerOpts)
	}
	m = press(m, "o")
	if m.explorerOpts.SortCol != "id" || !m.explorerOpts.SortDesc {
		t.Fatalf("expected descending sort, got %+v", m.explorerOpts)
	}
	m = press(m, "o")
	if m.explorerOpts.SortCol != "" {
		t.Fatalf("expected the sort to switch off, got %+v", m.explorerOpts)
	}
	m = press(m, "right", "o", "o")
	if m.explorerOpts.SortCol != "name" || !m.explorerOpts.SortDesc {
		t.Fatalf("expected a new column to start over, got %+v", m.explorerOpts)
	}

	m = press(m, "-")
	if m.gridPageSize != 50 {
		t.Fatalf("50 is the smallest page, got %d", m.gridPageSize)
	}
	m = press(m, "+", "=", "+", "+")
	if m.gridPageSize != 200 || m.explorerOpts.PageSize != 200 {
		t.Fatalf("expected the largest page, got %d/%d", m.gridPageSize, m.explorerOpts.PageSize)
	}
	m = press(m, "-")
	if m.gridPageSize != 100 {
		t.Fatalf("expected 100 rows per page, got %d", m.gridPageSize)
	}
	// the page size outlives the open table
	m.resetGridState()
	if m.explorerOpts.PageSize != 100 || m.explorerOpts.SortCol != "" || m.tableDetailView != detailViewData {
		t.Fatalf("expected page size kept and the rest reset, got %+v view=%d", m.explorerOpts, m.tableDetailView)
	}
}

func TestColumnPicker(t *testing.T) {
	cols := []gridColumn{{name: "id", dataType: "integer"}, {name: "name", dataType: "text"}, {name: "note", dataType: "text"}}
	d := gridDetail("users", cols, [][]any{{int64(1), "a", "x"}})
	m := gridModel(t, d)

	m = press(m, "f")
	if m.modal != modalColPicker || m.colPickerState.cursor != 0 {
		t.Fatalf("expected the column picker at the focused column, got modal=%d", m.modal)
	}
	m = press(m, "down", "space", "esc")
	if m.modal != modalNone || !m.hiddenColumnMask(d)[1] || m.hiddenColumnMask(d)[0] {
		t.Fatalf("expected the second column hidden after applying, got %v", m.hiddenColumnMask(d))
	}
	// the cursor never rests on a hidden column
	m = press(m, "right")
	if m.explorerColCursor != 2 {
		t.Fatalf("expected the cursor to skip the hidden column, got %d", m.explorerColCursor)
	}
	if status := plain(m.gridStatusLine()); !strings.Contains(status, "2/3 cols") {
		t.Errorf("status should count the shown columns: %q", status)
	}

	// 'a' hides everything but the cursor column, and again shows all
	m = press(gridModel(t, d), "f", "a")
	if shown := m.colPickerState.hidden; shown[0] || !shown[1] || !shown[2] {
		t.Fatalf("expected only the cursor column shown, got %v", shown)
	}
	m = press(m, "esc", "f", "a", "esc")
	if mask := m.hiddenColumnMask(d); mask != nil {
		t.Fatalf("expected every column shown again, got %v", mask)
	}
}

func TestRowKeyColumns(t *testing.T) {
	pk := []gridColumn{{name: "name"}, {name: "id", key: "PK,FK"}}
	if got := rowKeyColumns(pk); len(got) != 1 || got[0] != 1 {
		t.Errorf("expected the primary key column, got %v", got)
	}
	uniq := []gridColumn{{name: "code", key: "UNI", unique: true}, {name: "v"}}
	if got := rowKeyColumns(uniq); len(got) != 1 || got[0] != 0 {
		t.Errorf("expected the unique column, got %v", got)
	}
	if got := rowKeyColumns([]gridColumn{{name: "a", key: "IDX"}}); got != nil {
		t.Errorf("expected no key for a plain index, got %v", got)
	}
	if got := rowKeyFor([]int{0}, []any{int64(1)}); len(got) != 1 {
		t.Errorf("expected the key to address a plain value, got %v", got)
	}
	if got := rowKeyFor([]int{0}, []any{nil}); got != nil {
		t.Errorf("a NULL in the key falls back to every column, got %v", got)
	}
}

func TestBindValue(t *testing.T) {
	integer := gridColumn{name: "n", number: numberInt}
	if v, err := bindValue(&integer, " 42 "); err != nil || v != int64(42) {
		t.Errorf("integer: got %v, %v", v, err)
	}
	if v, err := bindValue(&integer, "170141183460469231731687303715884105727"); err != nil || v != numberText("170141183460469231731687303715884105727") {
		t.Errorf("big integer should stay text: got %v, %v", v, err)
	}
	if _, err := bindValue(&integer, "12.5"); err == nil || !strings.Contains(err.Error(), "must be an integer") {
		t.Errorf("expected an integer error, got %v", err)
	}

	float := gridColumn{name: "f", number: numberFloat}
	if v, err := bindValue(&float, "1.5"); err != nil || v != 1.5 {
		t.Errorf("float: got %v, %v", v, err)
	}
	if _, err := bindValue(&float, "abc"); err == nil {
		t.Error("expected a float error")
	}

	decimal := gridColumn{name: "d", number: numberDecimal}
	if v, err := bindValue(&decimal, "19.99"); err != nil || v != "19.99" {
		t.Errorf("decimal should be passed as text: got %v, %v", v, err)
	}
	if _, err := bindValue(&decimal, "1,5"); err == nil {
		t.Error("expected a decimal error")
	}

	boolean := gridColumn{name: "b", boolean: true}
	for text, want := range map[string]bool{"true": true, "YES": true, "1": true, "false": false, "off": false, "0": false} {
		if v, err := bindValue(&boolean, text); err != nil || v != want {
			t.Errorf("bool %q: got %v, %v", text, v, err)
		}
	}
	if _, err := bindValue(&boolean, "maybe"); err == nil {
		t.Error("expected a boolean error")
	}

	binary := gridColumn{name: "p", binary: true}
	if v, err := bindValue(&binary, "AAH/"); err != nil || string(v.([]byte)) != string([]byte{0, 1, 255}) {
		t.Errorf("base64: got %v, %v", v, err)
	}
	if v, err := bindValue(&binary, "0x00ff"); err != nil || len(v.([]byte)) != 2 || v.([]byte)[1] != 255 {
		t.Errorf("hex: got %v, %v", v, err)
	}
	if _, err := bindValue(&binary, "not base64!!"); err == nil {
		t.Error("expected a binary error")
	}

	text := gridColumn{name: "t"}
	if v, err := bindValue(&text, "  keep spaces  "); err != nil || v != "  keep spaces  " {
		t.Errorf("text must not be trimmed: got %q, %v", v, err)
	}
}

func TestBuildRowStatements(t *testing.T) {
	cols := []gridColumn{
		{name: "id", dataType: "integer", key: "PK"},
		{name: "name", dataType: "text"},
		{name: "flag", dataType: "boolean", boolean: true},
		{name: "pic", dataType: "bytea", binary: true},
		{name: "seen", dataType: "timestamptz"},
	}
	old := []any{int64(7), "alice", true, []byte{1, 2}, time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)}
	changes := []rowChange{{col: 1, val: "O'Reilly"}, {col: 2, val: nil}}

	up := buildRowUpdate("postgres", "public.users", cols, []int{0}, false, old, changes)
	if up.sql != "UPDATE \"public\".\"users\"\nSET \"name\" = $1, \"flag\" = $2\nWHERE \"id\" = $3" {
		t.Errorf("postgres update: %q", up.sql)
	}
	if len(up.args) != 3 || up.args[0] != "O'Reilly" || up.args[1] != nil || up.args[2] != int64(7) {
		t.Errorf("postgres update args: %#v", up.args)
	}
	if up.preview != "UPDATE \"public\".\"users\"\nSET \"name\" = 'O''Reilly', \"flag\" = NULL\nWHERE \"id\" = 7" {
		t.Errorf("postgres update preview: %q", up.preview)
	}
	if up.matchSQL != "SELECT COUNT(*) FROM \"public\".\"users\"\nWHERE \"id\" = $1" || up.countFirst || up.noopPossible {
		t.Errorf("postgres update match: %q first=%v noop=%v", up.matchSQL, up.countFirst, up.noopPossible)
	}

	// on screen a statement keeps its lines: a break or tab inside a string is
	// a symbol, the same on every engine
	broken := []rowChange{{col: 1, val: "a\nb\tc\r\nd"}}
	pg := buildRowUpdate("postgres", "public.users", cols, []int{0}, false, old, broken)
	if pg.preview != "UPDATE \"public\".\"users\"\nSET \"name\" = 'a\nb\tc\r\nd'\nWHERE \"id\" = 7" {
		t.Errorf("postgres preview: %q", pg.preview)
	}
	if pg.display != "UPDATE \"public\".\"users\"\nSET \"name\" = 'a⏎b⇥c␍⏎d'\nWHERE \"id\" = 7" {
		t.Errorf("postgres display: %q", pg.display)
	}
	if ch := buildRowUpdate("clickhouse", "users", cols, []int{0}, false, old, broken); !strings.Contains(ch.display, "`name` = 'a⏎b⇥c␍⏎d'") {
		t.Errorf("clickhouse display: %q", ch.display)
	}

	my := buildRowUpdate("mysql", "users", cols, allColumns(len(cols)), true, old, changes)
	if my.sql != "UPDATE `users`\nSET `name` = ?, `flag` = ?\nWHERE `id` <=> ? AND `name` <=> ? AND `flag` <=> ? AND `pic` <=> ? AND `seen` <=> ?" {
		t.Errorf("mysql update without a key: %q", my.sql)
	}
	if !strings.Contains(my.preview, "`pic` <=> X'0102'") || !strings.Contains(my.preview, "`seen` <=> '2024-01-02 03:04:05'") {
		t.Errorf("mysql literals: %q", my.preview)
	}
	if !my.noopPossible || my.countFirst {
		t.Errorf("mysql reports changed rows: noop=%v first=%v", my.noopPossible, my.countFirst)
	}

	ch := buildRowUpdate("clickhouse", "users", cols, []int{0}, false, old, changes)
	if ch.sql != "ALTER TABLE `users`\nUPDATE `name` = 'O\\'Reilly', `flag` = NULL\nWHERE `id` = 7\nSETTINGS mutations_sync = 2" {
		t.Errorf("clickhouse update: %q", ch.sql)
	}
	if len(ch.args) != 0 || !ch.countFirst {
		t.Errorf("clickhouse update should run unbound and count first: args=%v first=%v", ch.args, ch.countFirst)
	}
	if lit, ok := gridDialectFor("clickhouse").literal(old[4]); !ok || lit != "toDateTime64('2024-01-02 03:04:05.000000000', 9, '+00:00')" {
		t.Errorf("clickhouse time literal: %q %v", lit, ok)
	}
	if lit, ok := gridDialectFor("clickhouse").literal("a'b\\c\n\x00"); !ok || lit != `'a\'b\\c\n\0'` {
		t.Errorf("clickhouse string literal: %q", lit)
	}

	if ins := buildRowInsert("postgres", "users", cols, changes); ins.sql != "INSERT INTO \"users\" (\"name\", \"flag\")\nVALUES ($1, $2)" || len(ins.args) != 2 {
		t.Errorf("postgres insert: %q %v", ins.sql, ins.args)
	}
	if ins := buildRowInsert("postgres", "users", cols, nil); ins.sql != "INSERT INTO \"users\" DEFAULT VALUES" {
		t.Errorf("postgres insert with every column defaulted: %q", ins.sql)
	}
	if ins := buildRowInsert("mariadb", "users", cols, nil); ins.sql != "INSERT INTO `users` () VALUES ()" {
		t.Errorf("mariadb insert with every column defaulted: %q", ins.sql)
	}

	// ClickHouse leaves the other columns to their defaults, and names the
	// column most likely to have one when nothing is set
	generated := append(cols, gridColumn{name: "double", generated: true})
	if ins := buildRowInsert("clickhouse", "users", generated, changes[:1]); ins.sql != "INSERT INTO `users` (`name`)\nVALUES ('O\\'Reilly')" {
		t.Errorf("clickhouse insert: %q", ins.sql)
	}
	if ins := buildRowInsert("clickhouse", "users", generated, nil); ins.sql != "INSERT INTO `users` (`id`)\nVALUES (DEFAULT)" {
		t.Errorf("clickhouse insert with nothing set: %q", ins.sql)
	}

	del := buildRowDelete("mysql", "users", cols, []int{0}, false, old)
	if del.sql != "DELETE FROM `users`\nWHERE `id` = ?" || del.countFirst || del.noopPossible {
		t.Errorf("mysql delete: %q first=%v", del.sql, del.countFirst)
	}
	del = buildRowDelete("clickhouse", "users", cols, []int{0}, false, old)
	if del.sql != "DELETE FROM `users`\nWHERE `id` = 7\nSETTINGS lightweight_deletes_sync = 2" || !del.countFirst {
		t.Errorf("clickhouse delete: %q first=%v", del.sql, del.countFirst)
	}
}

func TestRowEditorFields(t *testing.T) {
	cols := []gridColumn{
		{name: "id", dataType: "integer", key: "PK", autoVal: true, serverDefault: true},
		{name: "name", dataType: "text"},
		{name: "note", dataType: "text", nullable: true, defVal: "'none'"},
		{name: "age", dataType: "integer", number: numberInt, nullable: true},
		{name: "payload", dataType: "jsonb", json: true, nullable: true},
		{name: "computed", dataType: "integer", generated: true},
		{name: "pic", dataType: "bytea", binary: true, nullable: true},
	}
	rows := [][]any{{int64(1), "alice", "multi\nline", int64(30), []byte(`{"a":1}`), int64(3), []byte{9}}}
	d := gridDetail("users", cols, rows)

	// a new row leaves every column to the database, and refuses to skip one
	// that is required
	st := newRowEditorState(d, "postgres", rowInsert, 0, false)
	if _, err := st.changes(); err == nil || !strings.Contains(err.Error(), "name is required") {
		t.Fatalf("expected the required column to be reported, got %v", err)
	}
	st.fields[1].omit, st.fields[1].raw = false, "bob"
	changes, err := st.changes()
	if err != nil || len(changes) != 1 || changes[0].col != 1 || changes[0].val != "bob" {
		t.Fatalf("expected only the name in the insert, got %v, %v", changes, err)
	}
	if st.focus != 0 || st.fields[6].omit != true {
		t.Errorf("generated columns are never written: %+v", st.fields[6])
	}

	// an edit writes only the touched fields
	st = newRowEditorState(d, "postgres", rowEdit, 0, false)
	if _, err := st.statement(); !errors.Is(err, errNoRowChanges) {
		t.Fatalf("expected no statement for an untouched row, got %v", err)
	}
	if !st.fields[2].multi {
		t.Error("a value with line breaks is edited with the multi-line editor")
	}
	st.fields[3].raw, st.fields[3].touched = "31", true
	stmt, err := st.statement()
	if err != nil || stmt.sql != "UPDATE \"users\"\nSET \"age\" = $1\nWHERE \"id\" = $2" || len(stmt.args) != 2 || stmt.args[0] != int64(31) {
		t.Fatalf("unexpected update %q %v %v", stmt.sql, stmt.args, err)
	}
	st.fields[2].touched, st.fields[2].isNull = true, true
	if stmt, _ = st.statement(); !strings.Contains(stmt.preview, `"note" = NULL, "age" = 31`) {
		t.Errorf("expected NULL in the preview: %q", stmt.preview)
	}
	st.fields[3].raw = "abc"
	if _, err := st.changes(); err == nil || !strings.Contains(err.Error(), "age must be an integer") {
		t.Errorf("expected an integer error, got %v", err)
	}
	st.fields[3].raw = "31"
	st.fields[1].touched, st.fields[1].isNull = true, true
	if _, err := st.changes(); err == nil || !strings.Contains(err.Error(), "cannot be NULL") {
		t.Errorf("expected a NOT NULL error, got %v", err)
	}

	// a duplicated row keeps its values but leaves the key to the database
	dup := newRowEditorState(d, "postgres", rowInsert, 0, true)
	if !dup.fields[0].omit || dup.fields[0].raw != "" {
		t.Errorf("the key column should start empty in a duplicate: %+v", dup.fields[0])
	}
	if dup.fields[1].omit || dup.fields[1].raw != "alice" || dup.fields[2].raw != "multi\nline" {
		t.Errorf("values should carry over to the duplicate: %+v", dup.fields[1:3])
	}

	// a table without a key matches every column
	keyless := gridDetail("logs", []gridColumn{{name: "a"}, {name: "b"}}, [][]any{{int64(1), "x"}})
	st = newRowEditorState(keyless, "postgres", rowEdit, 0, false)
	if key, all := st.address(); !all || len(key) != 2 {
		t.Errorf("expected every column to address the row, got %v all=%v", key, all)
	}
}

func TestRowEditorKeys(t *testing.T) {
	cols := []gridColumn{
		{name: "id", dataType: "integer", key: "PK", number: numberInt},
		{name: "name", dataType: "text"},
		{name: "payload", dataType: "jsonb", json: true, nullable: true},
	}
	rows := [][]any{{int64(1), "alice", []byte(`{"a":1}`)}}
	d := gridDetail("users", cols, rows)

	// typing on an open row and saving runs a write
	m := press(gridModel(t, d), "e", "9", "ctrl+s")
	if m.modal != modalRowEditor || !m.rowEditorState.saving || m.rowEditorState.fields[0].raw != "19" {
		t.Fatalf("expected a pending save, got modal=%d saving=%v raw=%q",
			m.modal, m.rowEditorState.saving, m.rowEditorState.fields[0].raw)
	}
	next, cmd := m.Update(msgRowWritten{table: "users", result: &rowWriteResult{op: "update", affected: 1, matched: 1}, editor: true})
	m = next.(dashboardModel)
	if cmd == nil || m.modal != modalNone || m.toast != "Updated 1 row in users" {
		t.Fatalf("expected the editor to close after the write, got modal=%d toast=%q", m.modal, m.toast)
	}

	// a failed write keeps the editor open with the reason
	m = press(gridModel(t, d), "e", "9", "ctrl+s")
	next, _ = m.Update(msgRowWritten{table: "users", err: errors.New("duplicate key"), editor: true})
	m = next.(dashboardModel)
	if m.modal != modalRowEditor || m.rowEditorState.saving || !strings.Contains(m.rowEditorState.errMsg, "duplicate key") {
		t.Fatalf("expected the editor to stay open with the error, got modal=%d msg=%q", m.modal, m.rowEditorState.errMsg)
	}

	// Esc on unsaved edits asks first; n keeps editing, y discards
	m = press(gridModel(t, d), "e", "9", "esc")
	if !m.rowEditorState.discard || m.modal != modalRowEditor {
		t.Fatalf("expected a discard prompt, got discard=%v modal=%d", m.rowEditorState.discard, m.modal)
	}
	m = press(m, "n")
	if m.rowEditorState.discard {
		t.Fatal("expected to keep editing after n")
	}
	m = press(m, "esc", "y")
	if m.modal != modalNone {
		t.Fatalf("expected the editor to close after y, got modal=%d", m.modal)
	}

	// Ctrl+N toggles NULL; Ctrl+X opens the multi-line editor and applies
	m = press(gridModel(t, d), "e", "ctrl+n")
	if !m.rowEditorState.fields[0].isNull || !m.rowEditorState.fields[0].touched {
		t.Fatalf("expected the focused field to become NULL: %+v", m.rowEditorState.fields[0])
	}
	// toggling NULL off an existing row turns the field into an empty value
	m = press(m, "ctrl+n")
	if f := m.rowEditorState.fields[0]; f.isNull || !f.touched || f.raw != "1" {
		t.Fatalf("expected the field back to its value, got %+v", f)
	}
	// toggling NULL off a row value turns the field into an empty value
	nulled := gridDetail("users", []gridColumn{
		{name: "id", dataType: "integer", key: "PK", number: numberInt},
		{name: "name", dataType: "text"},
		{name: "note", dataType: "text", nullable: true},
	}, [][]any{{int64(1), "alice", nil}})
	m2 := press(gridModel(t, nulled), "e", "tab", "tab", "ctrl+n")
	if f := m2.rowEditorState.fields[2]; f.isNull || !f.touched || f.raw != "" {
		t.Fatalf("expected NULL turned into an empty value, got %+v", f)
	}
	if changes, _ := m2.rowEditorState.changes(); len(changes) != 1 || changes[0].col != 2 || changes[0].val != "" {
		t.Errorf("expected the empty value to be written, got %+v", changes)
	}
	m = press(m, "tab", "ctrl+x", "!", "ctrl+s")
	if m.modal != modalRowEditor || m.rowEditorState.fields[1].raw != "alice!" {
		t.Fatalf("expected the multi-line edit applied, got modal=%d raw=%q", m.modal, m.rowEditorState.fields[1].raw)
	}
	// the multi-line editor keeps a tab, which the text area alone replaces
	// with spaces
	tabbed := gridDetail("users", []gridColumn{
		{name: "id", dataType: "integer", key: "PK", number: numberInt},
		{name: "name", dataType: "text"},
	}, [][]any{{int64(1), "a\nb\tc"}})
	m3 := press(gridModel(t, tabbed), "e", "tab", "ctrl+x", "!", "ctrl+s")
	if m3.modal != modalRowEditor || m3.rowEditorState.fields[1].raw != "a\nb\tc!" {
		t.Fatalf("expected the tab kept through the field editor, got modal=%d raw=%q", m3.modal, m3.rowEditorState.fields[1].raw)
	}
	m = press(m, "tab", "ctrl+x", "{", "ctrl+s")
	if m.modal != modalFieldEditor || !strings.Contains(m.fieldEditorState.errMsg, "Invalid JSON") {
		t.Fatalf("expected invalid JSON to be refused, got modal=%d msg=%q", m.modal, m.fieldEditorState.errMsg)
	}
	m = press(m, "esc")
	if m.modal != modalRowEditor || m.rowEditorState.fields[2].raw != `{"a":1}` {
		t.Fatalf("expected Esc to drop the field edit, got modal=%d raw=%q", m.modal, m.rowEditorState.fields[2].raw)
	}

	// an untouched row closes without a prompt; nothing to save says so
	m = press(gridModel(t, d), "e", "esc")
	if m.modal != modalNone {
		t.Fatalf("expected the editor to close, got %d", m.modal)
	}
	m = press(gridModel(t, d), "e", "ctrl+s")
	if m.modal != modalRowEditor || !strings.Contains(m.rowEditorState.errMsg, "Nothing to save") {
		t.Fatalf("expected a nothing-to-save message, got %q", m.rowEditorState.errMsg)
	}

	// view mode opens on Enter and switches to edit with e
	m = press(gridModel(t, d), "enter")
	if m.modal != modalRowEditor || m.rowEditorState.mode != rowView {
		t.Fatalf("expected the row editor in view mode, got modal=%d mode=%d", m.modal, m.rowEditorState.mode)
	}
	m = press(m, "e")
	if m.rowEditorState.mode != rowEdit {
		t.Fatal("expected e to switch the view to edit")
	}
	if view := plain(renderRowEditor(&m.rowEditorState, 120, 40)); !strings.Contains(view, "SQL to run") ||
		!strings.Contains(view, "Nothing changed yet") || !strings.Contains(view, "Ctrl+S") {
		t.Errorf("edit form missing its parts:\n%s", view)
	}

	// n starts a new row and p a duplicate; read-only rows get neither
	if m := press(gridModel(t, d), "n"); m.modal != modalRowEditor || m.rowEditorState.mode != rowInsert {
		t.Fatalf("expected a new-row form from n, got modal=%d mode=%d", m.modal, m.rowEditorState.mode)
	}
	if m := press(gridModel(t, d), "p"); m.modal != modalRowEditor || m.rowEditorState.mode != rowInsert || m.rowEditorState.fields[1].raw != "alice" {
		t.Fatalf("expected a duplicated row from p, got modal=%d mode=%d", m.modal, m.rowEditorState.mode)
	}
	readonly := gridDetail("v", cols, rows)
	readonly.readonly = "view: read-only"
	for _, key := range []string{"e", "n", "p", "d"} {
		if m := press(gridModel(t, readonly), key); m.modal != modalNone || m.confirmMode != "" {
			t.Fatalf("expected %q to do nothing on a read-only table, got modal=%d confirm=%q", key, m.modal, m.confirmMode)
		}
	}
}

func TestDeleteRow(t *testing.T) {
	cols := []gridColumn{{name: "id", dataType: "integer", key: "PK"}, {name: "name"}}
	rows := [][]any{{int64(1), "alice"}, {int64(2), "bob"}}
	d := gridDetail("users", cols, rows)

	m := press(gridModel(t, d), "d")
	if m.confirmMode != "deleteRow" || m.rowDeleteState.summary != "id = 1" {
		t.Fatalf("expected a delete confirmation for row 1, got %q %q", m.confirmMode, m.rowDeleteState.summary)
	}
	if view := plain(m.View()); !strings.Contains(view, "Delete row from 'users'") || !strings.Contains(view, "cannot be undone") {
		t.Errorf("confirmation modal missing its text:\n%s", view)
	}
	m = press(m, "n")
	if m.confirmMode != "" || m.toast != "Cancelled" {
		t.Fatalf("expected the delete to be cancelled, got %q %q", m.confirmMode, m.toast)
	}
	m = press(gridModel(t, d), "down", "d", "y")
	if m.confirmMode != "" || !strings.Contains(m.busy, "Deleting") {
		t.Fatalf("expected the delete to start, got confirm=%q busy=%q", m.confirmMode, m.busy)
	}

	// a table without a key says so
	keyless := gridDetail("k", []gridColumn{{name: "a"}, {name: "b"}}, [][]any{{int64(1), "x"}, {int64(1), "x"}})
	m = press(gridModel(t, keyless), "d")
	if !m.rowDeleteState.keyless {
		t.Fatal("expected the keyless table to be flagged")
	}
	if view := plain(m.View()); !strings.Contains(view, "no primary or unique key") {
		t.Errorf("expected the keyless warning:\n%s", view)
	}
}

func TestCopyMenuAndForeignKeyJump(t *testing.T) {
	cols := []gridColumn{{name: "order_id", dataType: "integer", key: "PK"}, {name: "user_id", dataType: "bigint", key: "FK"}, {name: "total"}}
	rows := [][]any{{int64(5), int64(7), 9.5}}
	d := gridDetail("orders", cols, rows)

	m := press(gridModel(t, d), "c")
	if m.modal != modalCopyMenu || len(m.copyMenuState.items) != 4 {
		t.Fatalf("expected the copy menu with four items, got modal=%d items=%d", m.modal, len(m.copyMenuState.items))
	}
	items := m.copyMenuState.items
	if items[0].text != "5" || !strings.Contains(items[1].text, `"user_id": 7`) {
		t.Errorf("unexpected cell/JSON items: %#v", items[:2])
	}
	if !strings.HasPrefix(items[2].text, "INSERT INTO \"orders\" (\"order_id\", \"user_id\", \"total\")\nVALUES (5, 7, 9.5);") {
		t.Errorf("unexpected INSERT: %q", items[2].text)
	}
	if items[3].text != "UPDATE \"orders\"\nSET \"user_id\" = 7, \"total\" = 9.5\nWHERE \"order_id\" = 5;" {
		t.Errorf("unexpected UPDATE: %q", items[3].text)
	}

	// g on a foreign key opens the referenced table filtered to that row
	graph := &tableSchemaGraph{relations: []tableRelation{{fromTable: "orders", fromCol: "user_id", toTable: "users", toCol: "id"}}}
	m = gridModel(t, d)
	m.tableSchema = graph
	m.detailTables = []string{"users", "orders"}
	m = press(m, "right", "g")
	if m.selectedTable != "users" || m.explorerOpts.Filter != `"id" = 7` || m.tableDetail != nil {
		t.Fatalf("expected the parent table filtered to the row, got table=%q filter=%q", m.selectedTable, m.explorerOpts.Filter)
	}
	// on a column that is not a foreign key it says so
	m = press(gridModel(t, d), "g")
	if !strings.Contains(m.toast, "is not a foreign key") || m.selectedTable != "orders" {
		t.Fatalf("expected a toast about the missing foreign key, got %q", m.toast)
	}

	// E exports the open table
	m = press(gridModel(t, d), "E")
	if m.modal != modalExport || !m.exportState.grid || !strings.HasPrefix(m.exportState.input.Value(), "export_app_pg_orders_") {
		t.Fatalf("expected a table export, got modal=%d grid=%v name=%q", m.modal, m.exportState.grid, m.exportState.input.Value())
	}
	if view := plain(m.View()); !strings.Contains(view, "Export Table Rows") {
		t.Errorf("export modal should name what it exports:\n%s", view)
	}
}

func TestDescribeRowWrite(t *testing.T) {
	cases := []struct {
		res      rowWriteResult
		keyless  bool
		want     string
		wantErrs bool
	}{
		{rowWriteResult{op: "insert"}, false, "Inserted 1 row into users", false},
		{rowWriteResult{op: "delete", affected: 1, matched: 1}, false, "Deleted 1 row from users", false},
		{rowWriteResult{op: "delete", affected: 2, matched: 2}, true, "Deleted 2 rows from users: no key, so every identical row was deleted", false},
		{rowWriteResult{op: "delete", missing: true}, false, "0 rows deleted from users: the row changed or was removed since it was loaded", true},
		{rowWriteResult{op: "update", affected: 1, matched: 1}, false, "Updated 1 row in users", false},
		{rowWriteResult{op: "update", noop: true, matched: 1}, false, "No change to users: the row already holds these values", false},
		{rowWriteResult{op: "update", affected: 3, matched: 3}, true, "Updated 3 rows in users: no key, so every identical row was updated", false},
		{rowWriteResult{op: "update", affected: 2, matched: 2}, false, "Updated 2 rows in users: the key matched several rows", false},
		{rowWriteResult{op: "update", missing: true}, false, "0 rows updated in users: the row changed or was removed since it was loaded", true},
	}
	for _, c := range cases {
		res := c.res
		got, isErr := describeRowWrite(&res, "users", c.keyless)
		if got != c.want || isErr != c.wantErrs {
			t.Errorf("describeRowWrite(%+v) = %q, %v; want %q, %v", c.res, got, isErr, c.want, c.wantErrs)
		}
	}
}

func TestMouseOnGrid(t *testing.T) {
	cols := []gridColumn{{name: "id", dataType: "integer", key: "PK"}, {name: "name"}, {name: "note"}}
	rows := make([][]any, 40)
	for i := range rows {
		rows[i] = []any{int64(i + 1), "name", "note"}
	}
	m := gridModel(t, gridDetail("users", cols, rows))
	stacked, leftW, leftH, _, _ := m.layoutDimensions()
	if stacked {
		t.Fatal("expected the side-by-side layout at 120 columns")
	}
	originX, headerY := m.gridOrigin(stacked, leftW, leftH)
	if originX != leftW+4 || headerY != 6 {
		t.Fatalf("unexpected grid origin %d,%d", originX, headerY)
	}
	if x, y := gridModel(t, gridDetail("users", cols, rows)).gridOrigin(true, 0, 5); x != 2 || y != 11 {
		t.Errorf("stacked origin: %d,%d", x, y)
	}

	// a click on a body cell selects that row and column
	next, _ := m.clickGrid(originX+m.gridLayout.colX[2], headerY+2+5, stacked, leftW, leftH, true)
	m = next.(dashboardModel)
	if m.explorerRowCursor != 5 || m.explorerColCursor != 2 {
		t.Fatalf("expected row 5, column 2, got %d,%d", m.explorerRowCursor, m.explorerColCursor)
	}
	// the row-number gutter keeps the column
	next, _ = m.clickGrid(originX+1, headerY+2+1, stacked, leftW, leftH, true)
	m = next.(dashboardModel)
	if m.explorerRowCursor != 1 || m.explorerColCursor != 2 {
		t.Fatalf("expected row 1 with the column kept, got %d,%d", m.explorerRowCursor, m.explorerColCursor)
	}

	// a header click sorts that column, but only when the pane already had focus
	next, _ = m.clickGrid(originX+m.gridLayout.colX[0], headerY, stacked, leftW, leftH, false)
	if m = next.(dashboardModel); m.explorerOpts.SortCol != "" {
		t.Fatalf("a first click only moves the focus, got sort %q", m.explorerOpts.SortCol)
	}
	next, _ = m.clickGrid(originX+m.gridLayout.colX[0], headerY, stacked, leftW, leftH, true)
	if m = next.(dashboardModel); m.explorerOpts.SortCol != "id" || m.explorerOpts.SortDesc || m.explorerColCursor != 0 {
		t.Fatalf("expected an ascending sort on id, got %+v col=%d", m.explorerOpts, m.explorerColCursor)
	}

	// the wheel scrolls the rows without moving the cursor
	m = gridModel(t, gridDetail("users", cols, rows))
	next, _ = m.scrollGridRows(3)
	if m = next.(dashboardModel); m.gridVOffset != 3 || m.explorerRowCursor != 0 {
		t.Fatalf("expected the window scrolled by 3, got offset=%d", m.gridVOffset)
	}
	next, _ = m.scrollGridRows(1000)
	if m = next.(dashboardModel); m.gridVOffset != len(rows)-(m.tableDetailVP.Height-2) {
		t.Fatalf("expected the window clamped to the last rows, got offset=%d", m.gridVOffset)
	}
}

func TestWrapPlainAndWritableEngines(t *testing.T) {
	got := wrapPlain("UPDATE t\nSET aaaaaaaaaaaaaaaa = 1, b = 2", 16)
	want := []string{"UPDATE t", "SET aaaaaaaaaaaa", "aaaa = 1, b = 2"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("wrapPlain = %q, want %q", got, want)
	}
	// a long statement breaks after a separator, when one fits in its second half
	if got := wrapPlain("SET a = 1, b = 2, c = 3", 16); strings.Join(got, "|") != "SET a = 1, |b = 2, c = 3" {
		t.Errorf("wrapPlain between parts: %q", got)
	}
	if got := wrapPlain("a\x1bb\nc", 40); len(got) != 2 || got[0] != `a\x1bb` {
		t.Errorf("escape sequences must not reach the terminal: %q", got)
	}

	for engine, writable := range map[string]bool{
		"MergeTree": true, "ReplacingMergeTree": true, "Memory": false, "Log": false, "Set": false, "View": false, "Distributed": false,
	} {
		if clickHouseWritableEngine(engine) != writable {
			t.Errorf("engine %q writable = %v, want %v", engine, !writable, writable)
		}
	}
}

func TestFieldTextCodec(t *testing.T) {
	values := []string{
		"plain text",
		"line one\nline two\ttabbed",
		"a\r\nb\rc",
		"ctrl\x01\x1bend\x7f",
		"c1\u0085\ufffdx",
		"\xff\xfebad utf8",
	}
	for _, v := range values {
		enc := encodeFieldText(v)
		ta := textarea.New()
		ta.SetValue(enc)
		if ta.Value() != enc {
			t.Errorf("text area altered %q into %q", enc, ta.Value())
		}
		if got := decodeFieldText(enc); got != v {
			t.Errorf("round trip of %q gave %q", v, got)
		}
	}

	// backslash escapes typed by hand are data
	typed := `{"a": "x\ny", "re": "\u00e9\d", "path": "C:\temp"}`
	if got := decodeFieldText(typed); got != typed {
		t.Errorf("typed text was decoded into %q", got)
	}
}

func TestRowEditorSQLBlock(t *testing.T) {
	cols := []gridColumn{{name: "id", dataType: "integer", key: "PK", number: numberInt}}
	row := []any{int64(1)}
	keys := []string{"e"}
	for n := range 40 {
		cols = append(cols, gridColumn{name: fmt.Sprintf("c%d", n+1), dataType: "text"})
		row = append(row, "v")
		keys = append(keys, "tab", "x")
	}
	m := press(gridModel(t, gridDetail("users", cols, [][]any{row})), keys...)
	view := plain(renderRowEditor(&m.rowEditorState, 120, 40))
	if strings.Contains(view, "WHERE") || !strings.Contains(view, "more lines, Ctrl+O shows all") {
		t.Errorf("expected a counted cut, got:\n%s", view)
	}
	m = press(m, "ctrl+o")
	view = plain(renderRowEditor(&m.rowEditorState, 120, 40))
	if !strings.Contains(view, `"c40" = 'vx'`) || !strings.Contains(view, `"id" = 1`) || strings.Contains(view, "more lines") {
		t.Errorf("expected the expanded statement in full, got:\n%s", view)
	}
}

// The diagram flag is true by default even for engines without an ERD. Those
// engines must keep list navigation and must not react to view keys at all.
func TestNonSQLEnginesKeepListNavigation(t *testing.T) {
	for _, provider := range []string{"redis", "valkey", "mongodb"} {
		t.Run(provider, func(t *testing.T) {
			m := newDashboardModel()
			m.busy = ""
			m.entries = []dbEntry{
				{db: &state.Database{Name: "app", Provider: provider, Port: 6379}, running: true},
			}
			m.applyFilter()
			next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
			m = next.(dashboardModel)
			m.activeTab, m.focusPane = 2, 1
			m.detailTables = []string{"first", "second", "third"}
			m.kvKeys = []providers.KVKeyInfo{{Key: "first"}, {Key: "second"}, {Key: "third"}}
			m.renderTableOverviewToVP()

			if !m.tableViewDiagram {
				t.Fatal("the default diagram flag should be set")
			}
			if m.erdOverviewActive() {
				t.Fatal("a non-SQL engine must never treat the diagram flag as active")
			}

			m = press(m, "down")
			if m.tableCursor != 1 {
				t.Errorf("down should move the list cursor, got %d", m.tableCursor)
			}
			m = press(m, "up")
			if m.tableCursor != 0 {
				t.Errorf("up should move the list cursor back, got %d", m.tableCursor)
			}

			m = press(m, "v", "f", "+", "-", "0")
			if !m.tableViewDiagram || m.modal != modalNone || m.erdZoom != 1 {
				t.Errorf("view keys should be inert, flag=%v modal=%v zoom=%d",
					m.tableViewDiagram, m.modal, m.erdZoom)
			}
			m = press(m, "down")
			if m.tableCursor != 1 {
				t.Errorf("list cursor stuck after view keys: %d", m.tableCursor)
			}
		})
	}

	// SQL keeps its view cycle and diagram keys.
	m := newDashboardModel()
	m.busy = ""
	m.entries = []dbEntry{
		{db: &state.Database{Name: "app", Provider: "postgres", Port: 5432}, running: true},
	}
	m.applyFilter()
	next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m = next.(dashboardModel)
	m.activeTab, m.focusPane = 2, 1
	m.detailTables = []string{"a", "b"}
	m.renderTableOverviewToVP()
	m = press(m, "v")
	if m.tableViewDiagram {
		t.Error("v should turn the SQL diagram flag off from its default")
	}
	if m.erdOverviewActive() {
		t.Error("leaving diagram mode should deactivate ERD keys")
	}
	m = press(m, "v")
	if !m.tableViewDiagram || !m.erdOverviewActive() {
		t.Error("v should turn the SQL diagram flag and ERD keys back on")
	}
}

// A periodic refresh re-renders the open key/collection detail. Scrolling
// must survive it; only opening another table resets the viewport.
func TestNonSQLDetailScrollSurvivesRefresh(t *testing.T) {
	m := newDashboardModel()
	m.busy = ""
	m.entries = []dbEntry{
		{db: &state.Database{Name: "app", Provider: "redis", Port: 6379}, running: true},
	}
	m.applyFilter()
	next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	m = next.(dashboardModel)
	m.activeTab, m.focusPane = 2, 1
	m.selectedTable = "user:1"
	m.tableDetail = &tableDetail{
		tableName: "user:1",
		kind:      providers.EngineKV,
		rawText:   strings.Repeat("a long value line\n", 80),
		pageSize:  50,
	}
	m.renderTableDetailToVP()
	m.tableDetailVP.SetYOffset(6)

	m.renderTableDetailToVP() // what msgDatabasesLoaded does every tick
	if got := m.tableDetailVP.YOffset; got != 6 {
		t.Errorf("refresh should keep the scroll offset, got %d", got)
	}

	m.resetGridState()
	if got := m.tableDetailVP.YOffset; got != 0 {
		t.Errorf("opening another table should reset the scroll, got %d", got)
	}
}

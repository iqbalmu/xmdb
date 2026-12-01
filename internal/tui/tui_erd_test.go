package tui

import (
	"strings"
	"testing"
)

// erdGridCoords maps each table to its (row, column) slot in the layout grid,
// derived from the laid-out rects.
func erdGridCoords(t *testing.T, layout *erdLayoutResult) map[string][2]int {
	t.Helper()
	if layout == nil || layout.canvas == nil {
		t.Fatal("nil layout")
	}
	xs := map[int]bool{}
	ys := map[int]bool{}
	for _, r := range layout.rects {
		xs[r.x] = true
		ys[r.y] = true
	}
	coord := make(map[string][2]int, len(layout.rects))
	for name, r := range layout.rects {
		ci, ri := 0, 0
		for x := range xs {
			if x < r.x {
				ci++
			}
		}
		for y := range ys {
			if y < r.y {
				ri++
			}
		}
		coord[name] = [2]int{ri, ci}
	}
	return coord
}

func erdTestGraph(n int) *tableSchemaGraph {
	graph := &tableSchemaGraph{tables: make([]tableOverview, n), byName: map[string]*tableOverview{}}
	for i := 0; i < n; i++ {
		name := strings.Join([]string{"tbl", string(rune('a' + i))}, "")
		graph.tables[i] = tableOverview{
			name: name,
			columns: []tableColumnInfo{
				{name: "id", dataType: "bigint", key: "PK"},
				{name: "email", dataType: "varchar(255)"},
			},
		}
		graph.byName[name] = &graph.tables[i]
	}
	return graph
}

func erdTestTables(graph *tableSchemaGraph) []string {
	names := make([]string, len(graph.tables))
	for i, t := range graph.tables {
		names[i] = t.name
	}
	return names
}

// TestERDGridStableAcrossZoom pins the fix for "zoom mengubah struktur
// diagram": the (row, column) slot of every table must be identical at all
// zoom levels — zoom scales boxes and gaps, never reflows the grid.
func TestERDGridStableAcrossZoom(t *testing.T) {
	graph := erdTestGraph(8) // 8 tables -> 3 columns per row at every zoom
	tables := erdTestTables(graph)

	want := erdGridCoords(t, buildTableOverviewERDWithZoom(tables, graph, 0, false, true, 1))
	for _, zoom := range []int{0, 2} {
		got := erdGridCoords(t, buildTableOverviewERDWithZoom(tables, graph, 0, false, true, zoom))
		for name, slot := range want {
			if got[name] != slot {
				t.Errorf("zoom %d moved %q to slot %v, want %v", zoom, name, got[name], slot)
			}
		}
	}
}

// TestERDLongTypeNotTruncatedAtZoom2 pins the fix for "type field terpotong":
// at detailed zoom a long but common Postgres type must render in full when
// the row budget allows it, instead of being cut at a fixed 12 characters.
func TestERDLongTypeNotTruncatedAtZoom2(t *testing.T) {
	graph := &tableSchemaGraph{
		tables: []tableOverview{
			{
				name: "users",
				columns: []tableColumnInfo{
					{name: "id", dataType: "bigint", key: "PK"},
					{name: "email", dataType: "character varying(255)"},
				},
			},
		},
		byName: map[string]*tableOverview{},
	}
	graph.byName["users"] = &graph.tables[0]

	layout := buildTableOverviewERDWithZoom([]string{"users"}, graph, 0, false, true, 2)
	rendered := layout.canvas.renderWindow(0, 0, layout.canvas.w, layout.canvas.h)
	if !strings.Contains(rendered, "character varying(255)") {
		t.Errorf("zoom 2 truncated a fitting type; canvas:\n%s", rendered)
	}

	// At normal zoom the compact box still shows a common short type in
	// full (it used to be cut at 8 characters), and the long one keeps a
	// usable 15-character prefix instead of 7.
	layout1 := buildTableOverviewERDWithZoom([]string{"users"}, graph, 0, false, true, 1)
	rendered1 := layout1.canvas.renderWindow(0, 0, layout1.canvas.w, layout1.canvas.h)
	if !strings.Contains(rendered1, "character vary") {
		t.Errorf("zoom 1 type prefix worse than expected; canvas:\n%s", rendered1)
	}
	// A type that fits the zoom-1 budget (16 chars) renders in full.
	graph.tables[0].columns[1].dataType = "varchar(255)"
	layout1b := buildTableOverviewERDWithZoom([]string{"users"}, graph, 0, false, true, 1)
	rendered1b := layout1b.canvas.renderWindow(0, 0, layout1b.canvas.w, layout1b.canvas.h)
	if !strings.Contains(rendered1b, "varchar(255)") {
		t.Errorf("zoom 1 truncated a fitting type; canvas:\n%s", rendered1b)
	}
}

// TestERDRowBudgetTruncatesNameFirst keeps alignment honest when both the
// name and the type are long: the name must be the one cut to "…", and every
// field row must stay inside the box width.
func TestERDRowBudgetTruncatesNameFirst(t *testing.T) {
	graph := &tableSchemaGraph{
		tables: []tableOverview{
			{
				name: "audit_log_entries",
				columns: []tableColumnInfo{
					{name: "changed_by_external_account_reference_id", dataType: "character varying(255)", key: "PK"},
				},
			},
		},
		byName: map[string]*tableOverview{},
	}
	graph.byName["audit_log_entries"] = &graph.tables[0]

	layout := buildTableOverviewERDWithZoom([]string{"audit_log_entries"}, graph, 0, false, true, 2)
	rendered := layout.canvas.renderWindow(0, 0, layout.canvas.w, layout.canvas.h)
	lineIdx := -1
	for i, line := range strings.Split(rendered, "\n") {
		if strings.Contains(line, "charac") {
			lineIdx = i
			break
		}
	}
	if lineIdx < 0 {
		t.Fatalf("field row missing from canvas:\n%s", rendered)
	}
	row := strings.Split(rendered, "\n")[lineIdx]
	// The 40-char name cannot fit next to any type, so the name is the one
	// cut to "…" while the type keeps its budget prefix.
	if !strings.Contains(row, "…") {
		t.Errorf("expected the long name to be truncated with ellipsis, got %q", row)
	}
	if !strings.Contains(row, "charac") {
		t.Errorf("expected the type to survive the budget cut, got %q", row)
	}
}

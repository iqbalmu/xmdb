package tui

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// Views of one open table, cycled with v.
const (
	detailViewData = iota
	detailViewStructure
	detailViewDiagram
)

// gridMaxColWidth caps a column so one long value cannot swallow the pane.
// The full value stays one keypress away in the row editor.
const gridMaxColWidth = 48

// typeTraits classifies a declared column type into the flags the grid and the
// row editor act on. The spelling follows the engine that reports it.
func typeTraits(provider, dataType string) gridColumn {
	t := strings.ToLower(strings.TrimSpace(dataType))
	if provider == "clickhouse" {
		// Nullable(..) and LowCardinality(..) wrap the stored type.
		wrapped := true
		for wrapped {
			wrapped = false
			for _, open := range []string{"nullable(", "lowcardinality("} {
				if strings.HasPrefix(t, open) && strings.HasSuffix(t, ")") {
					t = strings.TrimSpace(t[len(open) : len(t)-1])
					wrapped = true
					break
				}
			}
		}
	}
	base := t
	if i := strings.IndexByte(base, '('); i >= 0 {
		base = strings.TrimSpace(base[:i])
	}

	var col gridColumn
	switch base {
	case "json", "jsonb", "object", "variant", "dynamic":
		col.json = true
	case "boolean":
		col.boolean = provider == "postgres"
	case "bool":
		col.boolean = provider == "clickhouse"
	case "bytea", "blob", "varbinary", "binary", "tinyblob", "mediumblob", "longblob":
		col.binary = true
	case "geometry", "point", "linestring", "polygon",
		"multipoint", "multilinestring", "multipolygon", "geomcollection":
		// MySQL stores these as WKB; ClickHouse Point is a plain tuple
		col.binary = provider == "mysql" || provider == "mariadb"
	case "tinyint", "smallint", "mediumint", "int", "integer", "bigint":
		col.number = numberInt
	case "real", "double precision", "float", "double", "float32", "float64":
		col.number = numberFloat
	case "numeric", "decimal", "dec", "decimal32", "decimal64", "decimal128", "decimal256":
		col.number = numberDecimal
	default:
		if provider == "clickhouse" && clickhouseIntegerType(base) {
			col.number = numberInt
		}
	}
	return col
}

func clickhouseIntegerType(base string) bool {
	digits := ""
	switch {
	case strings.HasPrefix(base, "int"):
		digits = strings.TrimPrefix(base, "int")
	case strings.HasPrefix(base, "uint"):
		digits = strings.TrimPrefix(base, "uint")
	default:
		return false
	}
	return slices.Contains([]string{"8", "16", "32", "64", "128", "256"}, digits)
}

// sanitizeDisplay makes a value safe to show in a fixed-width terminal cell:
// line breaks become visible symbols, and control characters, invalid UTF-8
// and invisible format characters (zero-width marks, direction overrides)
// become escapes instead of reaching the terminal.
func sanitizeDisplay(s string) string {
	plain := true
	for i := range len(s) {
		if c := s[i]; c < 0x20 || c == 0x7f || c >= utf8.RuneSelf {
			plain = false
			break
		}
	}
	if plain {
		return s
	}

	var b strings.Builder
	b.Grow(len(s) + 8)
	for i := 0; i < len(s); {
		c := s[i]
		if c < utf8.RuneSelf {
			i++
			switch c {
			case '\n':
				b.WriteString("⏎")
			case '\r':
				b.WriteString("␍")
			case '\t':
				b.WriteString("⇥")
			default:
				if c < 0x20 || c == 0x7f {
					fmt.Fprintf(&b, `\x%02x`, c)
				} else {
					b.WriteByte(c)
				}
			}
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size <= 1 {
			fmt.Fprintf(&b, `\x%02x`, c)
			i++
			continue
		}
		i += size
		if unicode.Is(unicode.Cf, r) {
			fmt.Fprintf(&b, `\u%04x`, r)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func formatByteSize(n int) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	}
}

func binaryMarker(n int) string {
	return "<binary " + formatByteSize(n) + ">"
}

// jsonMarker replaces a JSON value that no longer fits its column with a
// note of how much is there.
func jsonMarker(v any) string {
	text := ""
	switch x := v.(type) {
	case string:
		text = x
	case []byte:
		text = string(x)
	}
	open, close := "{", "}"
	if strings.HasPrefix(text, "[") {
		open, close = "[", "]"
	}
	return fmt.Sprintf("%s… %s%s", open, formatByteSize(len(text)), close)
}

func formatNumber(v any) (string, bool) {
	switch x := v.(type) {
	case int:
		return strconv.Itoa(x), true
	case int8:
		return strconv.FormatInt(int64(x), 10), true
	case int16:
		return strconv.FormatInt(int64(x), 10), true
	case int32:
		return strconv.FormatInt(int64(x), 10), true
	case int64:
		return strconv.FormatInt(x, 10), true
	case uint:
		return strconv.FormatUint(uint64(x), 10), true
	case uint8:
		return strconv.FormatUint(uint64(x), 10), true
	case uint16:
		return strconv.FormatUint(uint64(x), 10), true
	case uint32:
		return strconv.FormatUint(uint64(x), 10), true
	case uint64:
		return strconv.FormatUint(x, 10), true
	case float32:
		return strconv.FormatFloat(float64(x), 'g', -1, 32), true
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64), true
	}
	return "", false
}

// quoteLookalike quotes an empty string and the four letters NULL, which would
// otherwise read exactly like SQL NULL.
func quoteLookalike(s string) string {
	if s == "" || s == "NULL" {
		return `"` + s + `"`
	}
	return s
}

// cellText is the plain text a value takes in the grid.
func cellText(col *gridColumn, v any) string {
	switch x := v.(type) {
	case nil:
		return "NULL"
	case []byte:
		if col.binary {
			return binaryMarker(len(x))
		}
		return quoteLookalike(sanitizeDisplay(string(x)))
	case string:
		return quoteLookalike(sanitizeDisplay(x))
	case bool:
		return strconv.FormatBool(x)
	case time.Time:
		return x.Format(time.RFC3339Nano)
	default:
		if s, ok := formatNumber(v); ok {
			return s
		}
		return sanitizeDisplay(valueText(col, v))
	}
}

// valueText is the exact text form of a value for the editor and clipboard:
// binary as base64, timestamps as RFC 3339, everything else as stored.
func valueText(col *gridColumn, v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case []byte:
		if col.binary {
			return base64.StdEncoding.EncodeToString(x)
		}
		return string(x)
	case string:
		return x
	case time.Time:
		return x.Format(time.RFC3339Nano)
	default:
		if s, ok := formatNumber(v); ok {
			return s
		}
		return fmt.Sprint(x)
	}
}

func jsonValue(col *gridColumn, v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return strconv.FormatFloat(x, 'g', -1, 64)
		}
		return x
	case bool, int64, uint64:
		return x
	case string:
		if col.json && json.Valid([]byte(x)) {
			return json.RawMessage(x)
		}
		return x
	case []byte:
		if col.binary {
			return base64.StdEncoding.EncodeToString(x)
		}
		if col.json && json.Valid(x) {
			return json.RawMessage(x)
		}
		return string(x)
	default:
		return valueText(col, v)
	}
}

// rowToJSON renders one row as pretty JSON: NULL as null, JSON columns as the
// JSON they hold, binary as base64.
func rowToJSON(cols []gridColumn, row []any) string {
	obj := make(map[string]any, len(cols))
	for j := range cols {
		if j >= len(row) {
			break
		}
		obj[cols[j].name] = jsonValue(&cols[j], row[j])
	}
	data, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		return "{}"
	}
	return string(data)
}

// buildGridCells derives the display text and column widths of a loaded page.
// A column is as wide as its widest value, capped at gridMaxColWidth.
func buildGridCells(cols []gridColumn, rows [][]any) ([][]string, []int) {
	cells := make([][]string, len(rows))
	for i, row := range rows {
		cells[i] = make([]string, len(cols))
		for j := range cols {
			if j < len(row) {
				cells[i][j] = cellText(&cols[j], row[j])
			}
		}
	}

	widths := make([]int, len(cols))
	for j := range cols {
		w := lipgloss.Width(headerLabel(&cols[j]))
		for i := range cells {
			if j < len(cells[i]) {
				w = max(w, lipgloss.Width(cells[i][j]))
			}
		}
		widths[j] = min(gridMaxColWidth, max(3, w))
	}

	// JSON that is cut by its column shows its size instead of a dangling
	// fragment. Short JSON keeps its text.
	for j := range cols {
		if !cols[j].json {
			continue
		}
		for i := range rows {
			if j < len(cells[i]) && lipgloss.Width(cells[i][j]) > widths[j] {
				cells[i][j] = jsonMarker(rows[i][j])
			}
		}
	}
	return cells, widths
}

// headerLabel is the column name with its key markers, the part of the header
// that always has to fit.
func headerLabel(col *gridColumn) string {
	if tag := keyTag(col); tag != "" {
		return col.name + " " + tag
	}
	return col.name
}

func keyTag(col *gridColumn) string {
	switch col.key {
	case "PK,FK", "PK", "FK":
		return col.key
	case "UNI":
		return "U"
	}
	return ""
}

// rowKeyColumns picks the columns that address one row: the primary key, else
// the unique columns, else nil, which means every column is matched.
func rowKeyColumns(cols []gridColumn) []int {
	var pk, uniq []int
	for j := range cols {
		switch {
		case strings.Contains(cols[j].key, "PK"):
			pk = append(pk, j)
		case cols[j].unique:
			uniq = append(uniq, j)
		}
	}
	if len(pk) > 0 {
		return pk
	}
	return uniq
}

// rowKeyFor returns the columns that address this row. A key column holding
// NULL is not matched by "=" and is not unique, so such rows fall back to
// matching every column.
func rowKeyFor(key []int, row []any) []int {
	if key == nil {
		return nil
	}
	for _, j := range key {
		if j < len(row) && row[j] == nil {
			return nil
		}
	}
	return key
}

func clampInt(v, lo, hi int) int {
	if hi < lo {
		return lo
	}
	return min(hi, max(lo, v))
}

// gridPeekMin is the least room at which the next column is drawn cut off at
// the pane edge instead of left out.
const gridPeekMin = 8

// gridLayout is the column window the rendered grid shows: whole columns from
// first on, as many as fit the pane width, then the next one cut off at the
// edge when that leaves room.
type gridLayout struct {
	rowNumW   int
	first     int   // first visible column
	moreLeft  int   // visible columns before the window
	leftMark  int   // width of the "‹N" cell, 0 when nothing is scrolled off
	colIdx    []int // visible column indexes, left to right
	colW      []int // drawn width of each visible column
	colX      []int // first cell of each visible column, relative to the viewport
	narrow    bool  // the first column is drawn narrower than its width
	peek      bool  // the last column is cut off at the pane edge
	moreRight int   // visible columns beyond the window
	rightMark int   // width of the "›N" cell, 0 when nothing is cut off
}

// whole reports whether column j is drawn at its full width.
func (l gridLayout) whole(j int, widths []int) bool {
	for k, idx := range l.colIdx {
		if idx == j {
			return l.colW[k] >= widths[j]
		}
	}
	return false
}

func computeGridLayout(widths []int, hidden []bool, first, rowNumW, viewW int) gridLayout {
	n := len(widths)
	visible := func(i int) bool { return i >= 0 && i < n && (hidden == nil || !hidden[i]) }

	start := clampInt(first, 0, max(0, n-1))
	for start < n && !visible(start) {
		start++
	}
	if start >= n {
		for start >= 0 && !visible(start) {
			start--
		}
	}
	lay := gridLayout{rowNumW: rowNumW}
	if start < 0 {
		return lay
	}
	lay.first = start
	for i := range start {
		if visible(i) {
			lay.moreLeft++
		}
	}
	var following []int
	for i := start; i < n; i++ {
		if visible(i) {
			following = append(following, i)
		}
	}

	avail := viewW - rowNumW - 3
	if lay.moreLeft > 0 {
		lay.leftMark = lipgloss.Width(fmt.Sprintf("‹%d", lay.moreLeft))
		avail -= lay.leftMark + 3
	}

	// fit draws whole columns from the start until the budget runs out. The
	// first column is always drawn, narrower than its width when it alone is
	// wider than the pane.
	fit := func(budget int) ([]int, []int, int) {
		var idx, w []int
		used := 0
		for k, j := range following {
			need := widths[j]
			if k > 0 {
				need += 3
			}
			if used+need > budget {
				break
			}
			idx = append(idx, j)
			w = append(w, widths[j])
			used += need
		}
		if len(idx) == 0 && budget > 0 {
			drawn := max(1, min(widths[start], budget))
			idx, w, used = []int{start}, []int{drawn}, drawn
		}
		return idx, w, used
	}

	fitted, fittedW, used := fit(avail)
	lay.colIdx, lay.colW = fitted, fittedW
	rest := following[min(len(lay.colIdx), len(following)):]
	if left := avail - used - 3; len(rest) > 0 && left >= gridPeekMin {
		// The next column peeks in, cut off at the pane edge. When more
		// columns follow it, the "›N" marker keeps its room.
		if len(rest) > 1 {
			left -= lipgloss.Width(fmt.Sprintf("›%d", len(rest)-1)) + 3
		}
		if left >= gridPeekMin {
			lay.colIdx = append(lay.colIdx, rest[0])
			lay.colW = append(lay.colW, left)
			lay.peek = true
			rest = rest[1:]
		}
	}
	if len(rest) > 0 {
		// The marker announces the columns cut off, when it fits behind them.
		mark := lipgloss.Width(fmt.Sprintf("›%d", len(rest)))
		if lay.peek || used+3+mark <= avail {
			lay.rightMark = mark
		}
	}
	lay.moreRight = len(rest)
	lay.narrow = len(lay.colIdx) > 0 && lay.colW[0] < widths[start]

	x := rowNumW + 3
	if lay.leftMark > 0 {
		x += lay.leftMark + 3
	}
	for i := range lay.colIdx {
		lay.colX = append(lay.colX, x)
		x += lay.colW[i] + 3
	}
	return lay
}

type lineBuilder struct{ b strings.Builder }

// cell writes text into a w-wide cell: cut with an ellipsis when it does not
// fit, padded when it is shorter.
func (lb *lineBuilder) cell(text string, w int, st lipgloss.Style) {
	if w <= 0 {
		return
	}
	if lipgloss.Width(text) > w {
		text = ansi.Truncate(text, w, "…")
	}
	if text == "" {
		text = " "
	}
	lb.b.WriteString(st.Width(w).MaxWidth(w).Render(text))
}

func (lb *lineBuilder) sep(st lipgloss.Style) {
	lb.b.WriteString(st.Render(" │ "))
}

func (m *dashboardModel) renderGridToVP() {
	d := m.tableDetail
	vp := &m.tableDetailVP
	viewW, viewH := max(1, vp.Width), max(1, vp.Height)
	lay := computeGridLayout(m.gridWidths(d), m.hiddenColumnMask(d), m.gridFirstCol, gridRowNumWidth(d), viewW)
	m.gridLayout = lay
	m.gridFirstCol = lay.first

	body := max(0, viewH-2)
	m.gridVOffset = clampInt(m.gridVOffset, 0, max(0, len(d.rows)-body))

	lines := make([]string, 0, viewH)
	lines = append(lines, m.gridHeaderLine(lay), gridSeparatorLine(lay))
	for i := m.gridVOffset; i < len(d.rows) && i < m.gridVOffset+body; i++ {
		lines = append(lines, m.gridRowLine(d, lay, i))
	}
	vp.SetContent(strings.Join(lines, "\n"))
	vp.GotoTop()
}

// gridWidths is the column widths the layout works with: the sorted column is
// two cells wider, for its arrow.
func (m dashboardModel) gridWidths(d *tableDetail) []int {
	if d.sortCol == "" {
		return d.colWidths
	}
	widths := slices.Clone(d.colWidths)
	for j := range d.cols {
		if d.cols[j].name == d.sortCol {
			widths[j] += 2
			break
		}
	}
	return widths
}

func gridRowNumWidth(d *tableDetail) int {
	last := d.page*max(1, d.pageSize) + len(d.rows)
	digits := len(strconv.FormatInt(max(d.totalRows, int64(last)), 10))
	return max(3, digits+1)
}

func (m *dashboardModel) gridHeaderLine(lay gridLayout) string {
	d := m.tableDetail
	var b lineBuilder
	b.cell("#", lay.rowNumW, styleGridHeaderName)
	b.sep(styleGridBorder)
	if lay.leftMark > 0 {
		b.cell(fmt.Sprintf("‹%d", lay.moreLeft), lay.leftMark, styleGridSecondary)
		b.sep(styleGridBorder)
	}
	for k, j := range lay.colIdx {
		col := &d.cols[j]
		w := lay.colW[k]
		left := col.name
		if d.sortCol == col.name {
			if d.sortDesc {
				left += " ▼"
			} else {
				left += " ▲"
			}
		}
		if tag := keyTag(col); tag != "" {
			left += " " + tag
		}
		if lipgloss.Width(left) > w {
			b.cell(left, w, styleGridHeaderName)
		} else {
			// the type rides on the right when the column has room for it
			dataType := col.dataType
			gap := w - lipgloss.Width(left)
			if lipgloss.Width(dataType)+1 > gap {
				dataType = ""
			} else {
				gap -= lipgloss.Width(dataType)
			}
			b.b.WriteString(styleGridHeaderName.Render(left) + strings.Repeat(" ", gap) + styleGridHeaderType.Render(dataType))
		}
		if k < len(lay.colIdx)-1 {
			b.sep(styleGridBorder)
		}
	}
	if lay.rightMark > 0 {
		b.sep(styleGridBorder)
		b.cell(fmt.Sprintf("›%d", lay.moreRight), lay.rightMark, styleGridSecondary)
	}
	return b.b.String()
}

func gridSeparatorLine(lay gridLayout) string {
	parts := []string{strings.Repeat("─", lay.rowNumW)}
	if lay.leftMark > 0 {
		parts = append(parts, strings.Repeat("─", lay.leftMark))
	}
	for _, w := range lay.colW {
		parts = append(parts, strings.Repeat("─", w))
	}
	if lay.rightMark > 0 {
		parts = append(parts, strings.Repeat("─", lay.rightMark))
	}
	return styleGridBorder.Render(strings.Join(parts, "─┼─"))
}

func (m *dashboardModel) gridRowLine(d *tableDetail, lay gridLayout, i int) string {
	active := m.focusPane == 1
	selected := i == m.explorerRowCursor
	text, null, num, border := styleGridCell, styleGridNull, styleGridRowNum, styleGridBorder
	if selected && active {
		text, null, num, border = styleGridRowText, styleGridRowNull, styleGridRowNumSel, styleGridRowBorder
	}

	rowNo := strconv.Itoa(d.page*max(1, d.pageSize) + i + 1)
	if selected && !active {
		rowNo = "▸" + rowNo
	}

	var b lineBuilder
	b.cell(rowNo, lay.rowNumW, num)
	b.sep(border)
	if lay.leftMark > 0 {
		b.cell("", lay.leftMark, text)
		b.sep(border)
	}
	for k, j := range lay.colIdx {
		st := text
		isNull := j < len(d.rows[i]) && d.rows[i][j] == nil
		if isNull {
			st = null
		}
		if selected && active && j == m.explorerColCursor {
			st = styleGridCellFocus
			if isNull {
				st = styleGridCellFocusNull
			}
		}
		if m.cellEdit.active && i == m.explorerRowCursor && j == m.explorerColCursor {
			f := m.cellEdit.st.fields[j]
			if f.isNull {
				b.cell("NULL", lay.colW[k], styleGridCellFocusNull)
			} else {
				// textinput.View reserves an extra cell for its blinking
				// cursor, which would cut a value that exactly fits the
				// column. Draw the visible slice with its caret marked
				// inside it instead.
				w := lay.colW[k]
				value := []rune(f.input.Value())
				pos := clampInt(f.input.Position(), 0, len(value))
				start := 0
				if len(value) > w {
					start = clampInt(pos, 0, len(value)-w)
				}
				visible := value[start:min(len(value), start+w)]
				var text strings.Builder
				for i, r := range visible {
					if start+i == pos {
						text.WriteString(lipgloss.NewStyle().Reverse(true).Render(string(r)))
					} else {
						text.WriteRune(r)
					}
				}
				b.cell(text.String(), w, styleGridCellFocus)
			}
		} else {
			b.cell(d.cells[i][j], lay.colW[k], st)
		}
		if k < len(lay.colIdx)-1 {
			b.sep(border)
		}
	}
	return b.b.String()
}

// gridStatusLine summarizes what the grid shows: the row range, the column
// window, anything that makes the rows read-only, the filter, the order and
// the load time.
func (m dashboardModel) gridStatusLine() string {
	d := m.tableDetail
	parts := make([]string, 0, 8)
	if m.cellEdit.active {
		name := ""
		if col := m.explorerColCursor; col >= 0 && col < len(m.tableDetail.cols) {
			name = m.tableDetail.cols[col].name
		}
		parts = append(parts, fmt.Sprintf("EDIT %s (Enter save • Tab next • Esc cancel)", name))
		if errMsg := m.cellEdit.st.errMsg; errMsg != "" {
			parts = append(parts, errMsg)
		}
	}
	if len(d.rows) > 0 {
		first := d.page*max(1, d.pageSize) + 1
		parts = append(parts, fmt.Sprintf("rows %d-%d of %d", first, first+len(d.rows)-1, d.totalRows))
	} else {
		parts = append(parts, fmt.Sprintf("0 rows of %d", d.totalRows))
	}

	mask := m.hiddenColumnMask(d)
	shown := len(d.cols)
	for _, hidden := range mask {
		if hidden {
			shown--
		}
	}
	lay := computeGridLayout(m.gridWidths(d), mask, m.gridFirstCol, gridRowNumWidth(d), max(1, m.tableDetailVP.Width))
	switch {
	case len(lay.colIdx) == 0:
		parts = append(parts, "0 cols")
	case lay.moreLeft+lay.moreRight > 0:
		parts = append(parts, fmt.Sprintf("cols %d-%d of %d", lay.colIdx[0]+1, lay.colIdx[len(lay.colIdx)-1]+1, len(d.cols)))
	case shown < len(d.cols):
		parts = append(parts, fmt.Sprintf("%d/%d cols", shown, len(d.cols)))
	default:
		parts = append(parts, fmt.Sprintf("%d cols", len(d.cols)))
	}

	switch {
	case d.readonly != "":
		parts = append(parts, d.readonly)
	case d.keyCols == nil:
		parts = append(parts, "no key: matches all columns")
	}
	if d.filter != "" {
		parts = append(parts, "WHERE "+d.filter)
	}
	switch {
	case d.sortCol != "":
		dir := "ASC"
		if d.sortDesc {
			dir = "DESC"
		}
		parts = append(parts, fmt.Sprintf("order by %s %s", d.sortCol, dir))
	case d.keyCols != nil:
		names := make([]string, 0, len(d.keyCols))
		for _, j := range d.keyCols {
			names = append(names, d.cols[j].name)
		}
		parts = append(parts, "order by "+strings.Join(names, ", ")+" (key)")
	default:
		parts = append(parts, "unordered")
	}
	parts = append(parts, fmt.Sprintf("%d/page", max(1, d.pageSize)))
	if d.loadTime > 0 {
		parts = append(parts, fmt.Sprintf("loaded in %s", d.loadTime.Round(time.Millisecond)))
	}

	name := styleGridHeaderName.Render(d.tableName)
	line := name + "  " + styleGridSecondary.Render(strings.Join(parts, "  •  "))
	if w := m.tableDetailVP.Width; w > 4 && lipgloss.Width(line) > w {
		line = ansi.Truncate(line, w-1, "…")
	}
	return line
}

func (m dashboardModel) hiddenColumnMask(d *tableDetail) []bool {
	if d == nil || len(m.gridHidden) == 0 {
		return nil
	}
	mask := make([]bool, len(d.cols))
	for j := range d.cols {
		mask[j] = m.gridHidden[m.gridColKey(d.tableName, d.cols[j].name)]
	}
	return mask
}

func (m dashboardModel) gridColKey(table, col string) string {
	dbName := ""
	if sel := m.selected(); sel != nil {
		dbName = sel.db.Name
	}
	return dbName + "\x00" + table + "\x00" + col
}

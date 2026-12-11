package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/atotto/clipboard"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/iqbalmu/xmdb/internal/state"
)

var errNoRowChanges = errors.New("no field changed yet")

// --- Row editor ---

type rowMode uint8

const (
	rowView rowMode = iota
	rowEdit
	rowInsert
)

// rowField is one column of the row editor.
type rowField struct {
	input   textinput.Model
	raw     string // the value's exact text
	multi   bool   // raw holds line breaks or tabs: the multi-line editor edits it
	isNull  bool
	omit    bool // insert only: left out of the statement so the column default applies
	touched bool
}

type rowEditorState struct {
	mode      rowMode
	table     string
	provider  string
	rowNum    int // 1-based position of the row in the table, 0 when inserting
	cols      []gridColumn
	old       []any // the row as it was loaded
	key       []int
	fields    []rowField
	focus     int
	offset    int // first field shown
	vp        viewport.Model
	jsonStr   string
	viewLines int // lines of the view-mode text, to size the modal to its content
	errMsg    string
	discard   bool // asking whether to drop unsaved edits
	saving    bool
	readonly  string
	fullSQL   bool // the SQL block shows the whole statement, up to what fits
}

// cellEditState keeps a row editor open over the grid's active cell. It reuses
// the modal's field codecs and statement builder but never takes the screen.
type cellEditState struct {
	active bool
	st     rowEditorState
}

// newRowEditorState opens the row at rowIdx of the loaded page. With copyFrom
// set it starts as a new row carrying that row's values, minus the columns the
// database assigns.
func newRowEditorState(d *tableDetail, provider string, mode rowMode, rowIdx int, copyFrom bool) rowEditorState {
	st := rowEditorState{
		mode:     mode,
		table:    d.tableName,
		provider: provider,
		key:      d.keyCols,
		readonly: d.readonly,
		cols:     d.cols,
	}
	if mode != rowInsert {
		st.rowNum = d.page*max(1, d.pageSize) + rowIdx + 1
		st.old = slices.Clone(d.rows[rowIdx])
		st.vp = viewport.New(60, 12)
		text := rowViewText(d.cols, st.old)
		st.vp.SetContent(text)
		st.viewLines = strings.Count(text, "\n") + 1
		st.jsonStr = rowToJSON(d.cols, st.old)
	}

	for i := range d.cols {
		var v any
		if rowIdx < len(d.rows) && i < len(d.rows[rowIdx]) {
			v = d.rows[rowIdx][i]
		}
		// a duplicated row leaves its key to the database
		cleared := copyFrom && (slices.Contains(d.keyCols, i) || d.cols[i].autoVal || d.cols[i].generated)
		switch {
		case mode == rowInsert && !copyFrom, cleared:
			st.fields = append(st.fields, newRowField(d.cols[i], nil, true))
		default:
			st.fields = append(st.fields, newRowField(d.cols[i], v, false))
		}
	}
	st.focus = st.firstEditable()
	st.focusRowField(st.focus)
	return st
}

func newRowField(col gridColumn, v any, omitted bool) rowField {
	in := textinput.New()
	in.CharLimit = 0
	in.Prompt = ""
	in.PlaceholderStyle = styleGridSecondary
	raw := valueText(&col, v)
	f := rowField{input: in, raw: raw, omit: omitted, isNull: v == nil && !omitted}
	if needsMultiEdit(raw) {
		f.multi = true
	} else {
		f.input.SetValue(raw)
	}
	return f
}

// needsMultiEdit reports whether loading s into a text widget would change
// it: both widgets drop control characters and U+FFFD, the input turns a
// line break or tab into a space, and the text area turns a tab into four
// spaces and a carriage return into a line break.
func needsMultiEdit(s string) bool {
	for _, r := range s {
		if r == utf8.RuneError || unicode.IsControl(r) {
			return true
		}
	}
	return false
}

// encodeFieldText makes a value safe for the text area: each character it
// would alter becomes a symbol, with a line break left as is.
func encodeFieldText(s string) string {
	if !needsMultiEdit(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 8)
	for start := 0; start < len(s); {
		r, size := utf8.DecodeRuneInString(s[start:])
		start += size
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&b, "⟨%02X⟩", s[start-1])
		case r == '\t':
			b.WriteString("⇥")
		case r == '\r':
			b.WriteString("␍")
		case r == '\n', r > 0x1f && r != 0x7f && r != utf8.RuneError && !unicode.IsControl(r):
			b.WriteString(s[start-size : start])
		case r < 0x20:
			b.WriteRune(0x2400 + r)
		case r == 0x7f:
			b.WriteString("␡")
		default:
			fmt.Fprintf(&b, "⟨%04X⟩", r)
		}
	}
	return b.String()
}

// decodeFieldText is the inverse of encodeFieldText.
func decodeFieldText(s string) string {
	if !strings.ContainsAny(s, "⇥␍␡⟨\u2400\u241f") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == '⇥':
			b.WriteByte('\t')
		case r >= 0x2400 && r <= 0x241f:
			b.WriteByte(byte(r - 0x2400))
		case r == 0x2421:
			b.WriteByte(0x7f)
		case r == '⟨':
			if symbol, n, ok := decodeFieldSymbol(s[i:]); ok {
				b.WriteString(symbol)
				size = n
			} else {
				b.WriteString("⟨")
			}
		default:
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	return b.String()
}

// decodeFieldSymbol reads the ⟨XX⟩ byte or ⟨XXXX⟩ rune that starts s and
// returns it with the bytes it takes.
func decodeFieldSymbol(s string) (text string, n int, ok bool) {
	n = 8
	if len(s) < n || s[5:8] != "⟩" {
		n = 10
		if len(s) < n || s[7:10] != "⟩" {
			return "", 0, false
		}
	}
	v, err := strconv.ParseUint(s[3:n-3], 16, 32)
	if err != nil {
		return "", 0, false
	}
	if n == 8 {
		return string([]byte{byte(v)}), n, true
	}
	if v < 0x80 || v > 0x10FFFF || (v >= 0xD800 && v <= 0xDFFF) {
		return "", 0, false
	}
	return string(rune(v)), n, true
}

func (st *rowEditorState) editableFields() []int {
	var out []int
	for i := range st.fields {
		if !st.cols[i].generated {
			out = append(out, i)
		}
	}
	return out
}

func (st *rowEditorState) firstEditable() int {
	for i := range st.fields {
		if !st.cols[i].generated {
			return i
		}
	}
	return 0
}

func (st *rowEditorState) focusRowField(i int) {
	if st.focus < len(st.fields) {
		st.fields[st.focus].input.Blur()
	}
	st.focus = i
	st.fields[i].input.Focus()
}

func (st *rowEditorState) moveFocus(delta int, wrap bool) {
	editable := st.editableFields()
	if len(editable) == 0 {
		return
	}
	pos := slices.Index(editable, st.focus)
	next := pos + delta
	if wrap {
		next = (next + len(editable)) % len(editable)
	} else {
		next = clampInt(next, 0, len(editable)-1)
	}
	st.focusRowField(editable[next])
}

func (st *rowEditorState) dirty() bool {
	return slices.ContainsFunc(st.fields, func(f rowField) bool { return f.touched })
}

// address returns the columns that address the loaded row.
func (st *rowEditorState) address() ([]int, bool) {
	if key := rowKeyFor(st.key, st.old); key != nil {
		return key, false
	}
	return allColumns(len(st.cols)), true
}

// changes lists the fields this edit writes, with their bound values.
func (st *rowEditorState) changes() ([]rowChange, error) {
	var changes []rowChange
	for i := range st.fields {
		col, f := &st.cols[i], &st.fields[i]
		switch {
		case col.generated, st.mode == rowEdit && !f.touched:
			continue
		case f.isNull:
			if !col.nullable {
				return nil, fmt.Errorf("%s cannot be NULL", col.name)
			}
		case st.mode == rowInsert && f.omit:
			if !col.nullable && !col.serverDefault && !col.autoVal {
				return nil, fmt.Errorf("%s is required: it has no default", col.name)
			}
			continue
		default:
			val, err := bindValue(col, f.raw)
			if err != nil {
				return nil, err
			}
			changes = append(changes, rowChange{col: i, val: val})
			continue
		}
		changes = append(changes, rowChange{col: i, val: nil})
	}
	return changes, nil
}

func (st *rowEditorState) statement() (rowStatement, error) {
	changes, err := st.changes()
	if err != nil {
		return rowStatement{}, err
	}
	if st.mode == rowInsert {
		return buildRowInsert(st.provider, st.table, st.cols, changes), nil
	}
	if len(changes) == 0 {
		return rowStatement{}, errNoRowChanges
	}
	key, all := st.address()
	return buildRowUpdate(st.provider, st.table, st.cols, key, all, st.old, changes), nil
}

// rowAddress returns the columns that address a loaded row.
func rowAddress(d *tableDetail, row []any) ([]int, bool) {
	if key := rowKeyFor(d.keyCols, row); key != nil {
		return key, false
	}
	return allColumns(len(d.cols)), true
}

// --- Row editor rendering ---

func padLine(s string, w int) string {
	if gap := w - lipgloss.Width(s); gap > 0 {
		return s + strings.Repeat(" ", gap)
	}
	return s
}

// wrapPlain wraps plain text to width, keeping its line breaks and escaping
// anything the terminal would act on.
func wrapPlain(text string, width int) []string {
	width = max(width, 4)
	var out []string
	for _, para := range strings.Split(text, "\n") {
		line := sanitizeDisplay(para)
		for lipgloss.Width(line) > width {
			cut := wrapCut(line, width)
			out = append(out, line[:cut])
			line = line[cut:]
		}
		out = append(out, line)
	}
	return out
}

// wrapCut returns where a line too wide for width breaks: after the last
// separator that fits, when it falls in the second half of the line, so a
// statement breaks between its parts; else at the first rune that does not fit.
func wrapCut(line string, width int) int {
	cut, w := 0, 0
	for i, r := range line {
		if w+lipgloss.Width(string(r)) > width {
			cut = i
			break
		}
		w += lipgloss.Width(string(r))
	}
	if cut == 0 {
		return utf8.RuneLen([]rune(line)[0])
	}
	best := 0
	for _, sep := range []string{", ", " AND "} {
		if i := strings.LastIndex(line[:cut], sep); i >= 0 && i+len(sep) >= cut/2 {
			best = max(best, i+len(sep))
		}
	}
	if best > 0 {
		return best
	}
	return cut
}

func omitHint(col *gridColumn) string {
	switch {
	case col.autoVal:
		return "(auto: assigned by the database)"
	case col.defVal != "":
		return "(default: " + col.defVal + ")"
	case col.serverDefault:
		return "(default: set by the database)"
	case col.nullable:
		return "(empty: NULL)"
	}
	return "(required)"
}

func rowFieldLine(col *gridColumn, f *rowField, focused bool, labelW, inputW int) string {
	name := ansi.Truncate(col.name, max(4, labelW-len(keyTag(col))-1), "…")
	mark, label := "  ", name
	if focused {
		mark, label = "▸ ", styleGridHeaderName.Render(name)
	}
	left := mark + label + " " + keyTag(col)

	var value string
	switch {
	case col.generated:
		value = padLine(styleGridSecondary.Render("(filled by the database)"), inputW)
	case f.isNull:
		value = padLine(styleGridNull.Render("NULL"), inputW)
	case f.multi:
		preview := sanitizeDisplay(f.raw)
		if focused {
			value = styleGridSecondary.Render("Ctrl+X: edit  ") + ansi.Truncate(preview, max(1, inputW-13), "…")
		} else {
			value = ansi.Truncate(preview, inputW, "…")
		}
	default:
		f.input.Width = inputW
		if f.omit {
			f.input.Placeholder = omitHint(col)
		}
		value = f.input.View()
	}
	return padLine(left, labelW+2) + styleGridBorder.Render(" │ ") + value
}

func rowFieldInfo(col *gridColumn, width int) string {
	detail := "NOT NULL"
	if col.nullable {
		detail = "NULL"
	}
	switch {
	case col.defVal != "":
		detail += ", default " + col.defVal
	case col.serverDefault:
		detail += ", default set by the database"
	case col.autoVal:
		detail += ", assigned by the database"
	}
	line := styleGridHeaderName.Render(col.name) + "  " + styleGridSecondary.Render(col.dataType+", "+detail)
	return ansi.Truncate(line, max(10, width), "…")
}

// sqlPreview is the statement Ctrl+S will run, or why it cannot be built yet.
func (st *rowEditorState) sqlPreview() (label, body string, bodyStyle lipgloss.Style) {
	label, bodyStyle = "SQL to run (Ctrl+S saves it)", lipgloss.NewStyle()
	stmt, err := st.statement()
	switch {
	case err == nil:
		body = stmt.display
	case errors.Is(err, errNoRowChanges):
		label, body, bodyStyle = "SQL to run", "Nothing changed yet: edit a field, or press Esc to close.", styleGridSecondary
	default:
		label, body, bodyStyle = "Cannot save yet", err.Error(), styleGridError
	}
	return label, body, bodyStyle
}

// sqlBudget is how many lines the SQL block takes: a few, so the form keeps
// its shape while typing, or as many as fit once it is expanded.
func sqlBudget(st *rowEditorState, width, height int) int {
	budget := clampInt(height/8, 2, 5)
	if st.fullSQL {
		_, body, _ := st.sqlPreview()
		budget = max(budget, min(len(wrapPlain(body, width)), max(2, height-12)))
	}
	return budget
}

func writeSQLBlock(b *strings.Builder, st *rowEditorState, width, budget int) {
	label, body, bodyStyle := st.sqlPreview()
	lines := wrapPlain(body, width)
	overflow := ""
	if len(lines) > budget {
		overflow = fmt.Sprintf("… %d more lines", len(lines)-budget+1)
		if !st.fullSQL {
			overflow += ", Ctrl+O shows all"
		}
		lines = lines[:budget-1]
	}
	b.WriteString(styleGridSecondary.Render(ansi.Truncate(label, width, "…")) + "\n")
	for n := range budget {
		switch {
		case n < len(lines):
			b.WriteString(bodyStyle.Render(lines[n]) + "\n")
		case n == len(lines) && overflow != "":
			b.WriteString(styleGridSecondary.Render(overflow) + "\n")
		default:
			b.WriteString("\n")
		}
	}
}

func renderRowEditor(st *rowEditorState, width, height int) string {
	w := min(96, max(50, width-10))
	innerW := max(24, w-4)
	var b strings.Builder

	if st.mode == rowView {
		b.WriteString(styleModalTitle.Render(fmt.Sprintf("Row %d of %s", st.rowNum, st.table)) + "\n\n")
		st.vp.Width, st.vp.Height = innerW, clampInt(st.viewLines, 3, clampInt(height-10, 3, 40))
		b.WriteString(st.vp.View() + "\n\n")
		hints := []keyHint{{key: "↑/↓", label: "scroll"}, {key: "c", label: "copy JSON"}, {key: "Esc", label: "close"}}
		if st.readonly == "" {
			hints = append(hints[:1], keyHint{key: "e", label: "edit"}, hints[1])
		}
		b.WriteString(renderKeycapHints(hints))
		return styleModal.Width(w).Render(b.String())
	}

	title := fmt.Sprintf("Edit row %d of %s", st.rowNum, st.table)
	if st.mode == rowInsert {
		title = "New row for " + st.table
	}
	b.WriteString(styleModalTitle.Render(title) + "\n\n")

	labelW := 10
	for i := range st.cols {
		labelW = max(labelW, lipgloss.Width(headerLabel(&st.cols[i])))
	}
	labelW = min(labelW, 30)
	inputW := max(8, innerW-labelW-3)
	budget := sqlBudget(st, innerW, height)
	vis := clampInt(height-9-budget, 3, len(st.fields))
	st.offset = clampInt(st.offset, 0, max(0, len(st.fields)-vis))
	if st.focus < st.offset {
		st.offset = st.focus
	} else if st.focus >= st.offset+vis {
		st.offset = st.focus - vis + 1
	}
	for i := st.offset; i < len(st.fields) && i < st.offset+vis; i++ {
		b.WriteString(rowFieldLine(&st.cols[i], &st.fields[i], i == st.focus, labelW, inputW) + "\n")
	}

	b.WriteString("\n" + rowFieldInfo(&st.cols[st.focus], innerW) + "\n\n")
	writeSQLBlock(&b, st, innerW, budget)
	b.WriteString("\n")

	switch {
	case st.saving:
		b.WriteString(styleGridSecondary.Render("Saving..."))
	case st.discard:
		b.WriteString(styleWarningText.Render("Discard your changes?  ") + renderKeycapHints([]keyHint{
			{key: "y", label: "discard"},
			{key: "n / Esc", label: "keep editing"},
		}))
	default:
		b.WriteString(renderKeycapHints([]keyHint{
			{key: "↑/↓", label: "field"},
			{key: "Ctrl+N", label: "NULL"},
			{key: "Ctrl+X", label: "multi-line"},
			{key: "Ctrl+S", label: "save"},
			{key: "Esc", label: "close"},
		}))
	}
	return styleModal.Width(w).Render(b.String())
}

// rowViewText lists a row as "name type: value", one field per line, with
// JSON indented and binary described.
func rowViewText(cols []gridColumn, row []any) string {
	nameW, typeW := 8, 6
	for i := range cols {
		if i < len(row) {
			nameW = max(nameW, lipgloss.Width(cols[i].name))
			typeW = max(typeW, lipgloss.Width(cols[i].dataType))
		}
	}
	nameW, typeW = min(nameW, 32), min(typeW, 28)
	nameStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("250"))

	var b strings.Builder
	for i := range cols {
		if i >= len(row) {
			break
		}
		name := ansi.Truncate(cols[i].name, nameW, "…")
		dataType := ansi.Truncate(cols[i].dataType, typeW, "…")
		label := padLine(nameStyle.Render(name), nameW) + " " + padLine(styleGridSecondary.Render(dataType), typeW) + ":"
		indent := strings.Repeat(" ", lipgloss.Width(label)+1)
		if row[i] == nil {
			b.WriteString(label + " " + styleGridNull.Render("NULL") + "\n")
			continue
		}
		text := valueText(&cols[i], row[i])
		if cols[i].json {
			text = prettyMaybeJSON(text)
		}
		if cols[i].binary {
			if text == "" {
				text = "<empty>"
			} else {
				text = "<binary " + formatByteSize(len(text)) + " base64>\n" + text
			}
		}
		for n, line := range strings.Split(text, "\n") {
			if n == 0 {
				b.WriteString(label + " " + sanitizeDisplay(line) + "\n")
			} else {
				b.WriteString(indent + sanitizeDisplay(line) + "\n")
			}
		}
	}
	return b.String()
}

// --- Row editor keys ---

func (m dashboardModel) openRowEditor(mode rowMode, copyFrom bool) (tea.Model, tea.Cmd, bool) {
	d := m.tableDetail
	sel := m.selected()
	if d == nil || sel == nil || d.readonly != "" {
		return m, nil, true
	}
	if mode != rowView && m.busy != "" {
		return m, nil, true
	}
	rowIdx := min(max(0, m.explorerRowCursor), max(0, len(d.rows)-1))
	if mode != rowInsert && len(d.rows) == 0 {
		return m, nil, true
	}
	st := newRowEditorState(d, sel.db.Provider, mode, rowIdx, copyFrom)
	m.rowEditorState = st
	m.modal = modalRowEditor
	if st.mode == rowView {
		return m, nil, true
	}
	return m, textinput.Blink, true
}

// startCellEdit opens the active grid cell for typing in place. Columns the
// row editor cannot write keep their editing in the modal.
func (m dashboardModel) startCellEdit() (tea.Model, tea.Cmd, bool) {
	d := m.tableDetail
	sel := m.selected()
	if d == nil || sel == nil || d.readonly != "" || m.busy != "" || len(d.cols) == 0 {
		return m, nil, true
	}
	col := clampInt(m.explorerColCursor, 0, len(d.cols)-1)
	m.explorerColCursor = col
	hidden := m.hiddenColumnMask(d)
	if hidden != nil && hidden[col] {
		return m, m.setToast("Column is hidden — show it with f", true), true
	}
	if d.cols[col].generated {
		return m, m.setToast(d.cols[col].name+" is generated by the database", true), true
	}
	if len(d.rows) == 0 {
		return m, m.setToast("No row to edit", true), true
	}
	st := newRowEditorState(d, sel.db.Provider, rowEdit, min(max(0, m.explorerRowCursor), len(d.rows)-1), false)
	if st.fields[col].multi {
		return m, m.setToast("Multi-line value: press e to use the row editor", true), true
	}
	st.focusRowField(col)
	m.cellEdit = cellEditState{active: true, st: st}
	m.renderTableDetailToVP()
	return m, textinput.Blink, true
}

// handleCellEditKey gives every key to the inline field until Enter commits or
// Esc cancels. The grid's one-letter commands are inert while typing.
func (m dashboardModel) handleCellEditKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	st := m.cellEdit.st
	if st.saving {
		return m, nil
	}
	col := clampInt(m.explorerColCursor, 0, len(st.fields)-1)
	switch msg.String() {
	case "esc":
		m.cellEdit.active = false
		m.renderTableDetailToVP()
		return m, m.setToast("Edit cancelled", false)
	case "enter":
		return m.commitCellEdit()
	case "tab":
		if m.moveCellEditNext() {
			return m, nil
		}
		return m.commitCellEdit()
	case "ctrl+n":
		f := &st.fields[col]
		f.isNull, f.touched = !f.isNull, true
		if !f.isNull {
			f.input.SetValue("")
		}
		st.errMsg = ""
		m.cellEdit.st = st
		m.renderTableDetailToVP()
		return m, nil
	default:
		return m.editCellField(msg)
	}
}

// editCellField forwards a key to the active field, using the same codec as
// the modal. Typing into a NULL field starts its value.
func (m dashboardModel) editCellField(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	st := m.cellEdit.st
	col := clampInt(m.explorerColCursor, 0, len(st.fields)-1)
	f := &st.fields[col]
	typing := msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace || msg.Type == tea.KeyCtrlV
	if typing && (!f.touched || f.isNull || f.omit) {
		// the first keystroke replaces the cell, as a spreadsheet cell does
		f.isNull, f.omit = false, false
		f.input.SetValue("")
	}
	var cmd tea.Cmd
	f.input, cmd = f.input.Update(msg)
	f.raw = f.input.Value()
	f.touched = true
	st.errMsg = ""
	m.cellEdit.st = st
	m.renderTableDetailToVP()
	return m, cmd
}

// moveCellEditNext accepts the current field and focuses the next editable
// column, scrolling the window so it stays visible. False means there is no
// next column, so the edit session commits.
func (m *dashboardModel) moveCellEditNext() bool {
	d, st := m.tableDetail, m.cellEdit.st
	hidden := m.hiddenColumnMask(d)
	for j := m.explorerColCursor + 1; j < len(d.cols); j++ {
		if (hidden != nil && hidden[j]) || d.cols[j].generated {
			continue
		}
		st.focusRowField(j)
		m.explorerColCursor = j
		m.cellEdit.st = st
		m.ensureColumnVisible()
		m.renderTableDetailToVP()
		return true
	}
	return false
}

// commitCellEdit writes every touched field with one statement, reusing the
// modal's statement builder and write command. Invalid values keep the editor
// open so the text can be corrected.
func (m dashboardModel) commitCellEdit() (tea.Model, tea.Cmd) {
	st := m.cellEdit.st
	stmt, err := st.statement()
	if err != nil {
		if errors.Is(err, errNoRowChanges) {
			m.cellEdit.active = false
			m.renderTableDetailToVP()
			return m, m.setToast("Nothing changed", false)
		}
		st.errMsg = err.Error()
		m.cellEdit.st = st
		m.renderTableDetailToVP()
		return m, m.setToast("Invalid value: "+shortError(err), true)
	}
	st.saving = true
	m.cellEdit.active = false
	m.rowEditorState = st
	m.renderTableDetailToVP()
	sel := m.selected()
	if sel == nil {
		return m, nil
	}
	return m, rowWriteCmd(sel.db, stmt, st.table, st.key == nil, true)
}

func (m dashboardModel) handleRowEditorKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	st := m.rowEditorState
	if st.mode == rowView {
		return m.handleRowViewKey(msg)
	}
	if st.saving {
		return m, nil
	}

	if st.discard {
		switch strings.ToLower(msg.String()) {
		case "y":
			m.modal = modalNone
			return m, m.setToast("Edit discarded", false)
		case "n", "esc", "q":
			st.discard = false
		}
		m.rowEditorState = st
		return m, nil
	}

	switch msg.String() {
	case "esc":
		if st.dirty() {
			st.discard, st.errMsg = true, ""
		} else {
			m.modal = modalNone
			return m, m.setToast("Edit cancelled", false)
		}
	case "up", "k", "shift+tab":
		st.moveFocus(-1, msg.String() == "shift+tab")
	case "down", "j", "tab", "enter":
		st.moveFocus(1, true)
	case "ctrl+n":
		if col := &st.cols[st.focus]; !col.generated {
			f := &st.fields[st.focus]
			if f.isNull {
				f.isNull = false
				if st.mode == rowInsert && f.raw == "" {
					f.omit = true
				} else {
					// the row held NULL: an empty value is now a change
					f.touched = true
				}
			} else {
				f.isNull, f.omit, f.touched = true, false, true
			}
			st.errMsg = ""
		}
	case "ctrl+x":
		return m.openFieldEditor()
	case "ctrl+s":
		return m.saveRow()
	case "ctrl+o":
		st.fullSQL = !st.fullSQL
	default:
		return m.editRowField(msg)
	}
	m.rowEditorState = st
	return m, nil
}

// editRowField forwards a key to the focused field. Typing into a NULL or
// unset field starts its value; multi-line values are only edited with Ctrl+X.
func (m dashboardModel) editRowField(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	st := m.rowEditorState
	col, f := &st.cols[st.focus], &st.fields[st.focus]
	if col.generated || f.multi {
		return m, nil
	}
	typing := msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace || msg.Type == tea.KeyCtrlV
	if typing && (f.isNull || f.omit) {
		f.isNull, f.omit = false, false
		f.input.SetValue("")
	}
	var cmd tea.Cmd
	f.input, cmd = f.input.Update(msg)
	f.raw = f.input.Value()
	f.touched = true
	st.errMsg = ""
	m.rowEditorState = st
	return m, cmd
}

func (m dashboardModel) saveRow() (tea.Model, tea.Cmd) {
	st := m.rowEditorState
	stmt, err := st.statement()
	if err != nil {
		st.errMsg = err.Error()
		if errors.Is(err, errNoRowChanges) {
			st.errMsg = "Nothing to save: no field was changed"
		}
		m.rowEditorState = st
		return m, nil
	}
	sel := m.selected()
	if sel == nil {
		m.modal = modalNone
		return m, nil
	}
	st.saving, st.errMsg = true, ""
	m.rowEditorState = st
	return m, rowWriteCmd(sel.db, stmt, st.table, st.key == nil, true)
}

func (m dashboardModel) handleRowViewKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	st := m.rowEditorState
	switch msg.String() {
	case "esc", "q", "enter":
		m.modal = modalNone
		return m, nil
	case "up", "k":
		st.vp.ScrollUp(1)
	case "down", "j":
		st.vp.ScrollDown(1)
	case "pgup", "ctrl+u":
		st.vp.ScrollUp(8)
	case "pgdown", "ctrl+d":
		st.vp.ScrollDown(8)
	case "c":
		if err := clipboard.WriteAll(st.jsonStr); err != nil {
			return m, m.setToast(fmt.Sprintf("Clipboard error: %v", err), true)
		}
		m.modal = modalNone
		return m, m.setToast("Copied row JSON to clipboard", false)
	case "e":
		if st.readonly != "" {
			return m, m.setToast(st.readonly, true)
		}
		st.mode = rowEdit
		st.offset = 0
		st.focusRowField(st.firstEditable())
		m.rowEditorState = st
		return m, textinput.Blink
	}
	m.rowEditorState = st
	return m, nil
}

// --- Multi-line field editor ---

type fieldEditorState struct {
	editor textarea.Model
	field  int
	title  string
	errMsg string
}

func (m dashboardModel) openFieldEditor() (tea.Model, tea.Cmd) {
	st := m.rowEditorState
	col := st.cols[st.focus]
	if col.generated {
		return m, nil
	}
	f := &st.fields[st.focus]
	f.isNull, f.omit, f.touched = false, false, true
	f.input.Blur()
	m.rowEditorState = st

	ta := textarea.New()
	ta.SetValue(encodeFieldText(f.raw))
	ta.ShowLineNumbers = false
	ta.CharLimit = 0
	ta.SetWidth(clampInt(m.width-12, 20, 110))
	ta.SetHeight(clampInt(m.height-11, 3, 30))
	ta.Focus()
	m.fieldEditorState = fieldEditorState{
		editor: ta,
		field:  st.focus,
		title:  fmt.Sprintf("%s  %s", col.name, col.dataType),
	}
	m.modal = modalFieldEditor
	return m, textarea.Blink
}

func (m dashboardModel) handleFieldEditorKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	st := m.fieldEditorState
	switch msg.String() {
	case "ctrl+s":
		text := decodeFieldText(st.editor.Value())
		if col := &m.rowEditorState.cols[st.field]; col.json && !json.Valid([]byte(text)) {
			st.errMsg = "Invalid JSON: fix it, or press Esc to drop the edit"
			m.fieldEditorState = st
			return m, nil
		}
		f := &m.rowEditorState.fields[st.field]
		f.raw, f.multi = text, needsMultiEdit(text)
		if !f.multi {
			f.input.SetValue(text)
		}
		m.rowEditorState.errMsg = ""
		m.modal = modalRowEditor
		return m.focusRowField()
	case "esc":
		m.modal = modalRowEditor
		return m.focusRowField()
	}
	var cmd tea.Cmd
	st.editor, cmd = st.editor.Update(msg)
	m.fieldEditorState = st
	return m, cmd
}

// focusRowField returns to the row editor with the edited field focused again.
func (m dashboardModel) focusRowField() (tea.Model, tea.Cmd) {
	m.rowEditorState.fields[m.rowEditorState.focus].input.Focus()
	return m, textinput.Blink
}

func renderFieldEditorModal(st fieldEditorState, width int) string {
	w := min(110, max(50, width-6))
	var b strings.Builder
	b.WriteString(styleModalTitle.Render("Edit field: "+st.title) + "\n\n")
	b.WriteString(st.editor.View() + "\n")
	if st.errMsg != "" {
		b.WriteString(styleGridError.Render(ansi.Truncate(st.errMsg, max(10, w), "…")) + "\n")
	}
	b.WriteString("\n" + renderKeycapHints([]keyHint{
		{key: "Ctrl+S", label: "apply"},
		{key: "Esc", label: "cancel"},
	}))
	return styleModal.Width(w).Render(b.String())
}

// --- Copy menu ---

type copyItem struct {
	label string
	text  string
}

type copyMenuState struct {
	items  []copyItem
	cursor int
}

func newCopyMenuState(d *tableDetail, provider string, rowIdx, colIdx int) copyMenuState {
	row := d.rows[rowIdx]
	col := d.cols[colIdx]
	items := []copyItem{
		{label: "cell value", text: valueText(&col, row[colIdx])},
		{label: "row as JSON", text: rowToJSON(d.cols, row)},
	}

	// statements built from the stored values of every writable column
	var writable []rowChange
	var nonKey []rowChange
	key, all := rowAddress(d, row)
	for i := range d.cols {
		if d.cols[i].generated {
			continue
		}
		writable = append(writable, rowChange{col: i, val: row[i]})
		if !all && !slices.Contains(key, i) {
			nonKey = append(nonKey, rowChange{col: i, val: row[i]})
		}
	}
	items = append(items, copyItem{label: "row as INSERT", text: buildRowInsert(provider, d.tableName, d.cols, writable).preview + ";"})
	items = append(items, copyItem{label: "row as UPDATE", text: buildRowUpdate(provider, d.tableName, d.cols, key, all, row, nonKey).preview + ";"})
	return copyMenuState{items: items}
}

func (m dashboardModel) handleCopyMenuKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	st := m.copyMenuState
	switch msg.String() {
	case "esc", "q":
		m.modal = modalNone
		return m, nil
	case "up", "k":
		st.cursor = max(0, st.cursor-1)
	case "down", "j":
		st.cursor = min(len(st.items)-1, st.cursor+1)
	case "enter", "c", " ":
		item := st.items[st.cursor]
		if err := clipboard.WriteAll(item.text); err != nil {
			return m, m.setToast(fmt.Sprintf("Clipboard error: %v", err), true)
		}
		m.modal = modalNone
		return m, m.setToast("Copied "+item.label, false)
	}
	m.copyMenuState = st
	return m, nil
}

func renderCopyMenuModal(st copyMenuState, width int) string {
	w := min(50, max(36, width-8))
	innerW := max(20, w-6)
	var b strings.Builder
	b.WriteString(styleModalTitle.Render("Copy") + "\n\n")
	for i, item := range st.items {
		if i == st.cursor {
			b.WriteString(styleSelectedRow.Width(innerW).Render("▸ "+item.label) + "\n")
		} else {
			b.WriteString("  " + item.label + "\n")
		}
	}
	b.WriteString("\n" + renderKeycapHints([]keyHint{
		{key: "↑/↓", label: "select"},
		{key: "Enter", label: "copy"},
		{key: "Esc", label: "close"},
	}))
	return styleModal.Width(w).Render(b.String())
}

// --- Column picker ---

type colPickerState struct {
	cols   []gridColumn
	hidden []bool
	cursor int
}

func (m dashboardModel) openColumnPicker() (tea.Model, tea.Cmd, bool) {
	d := m.tableDetail
	if d == nil || len(d.cols) == 0 {
		return m, nil, true
	}
	m.colPickerState = colPickerState{
		cols:   d.cols,
		hidden: m.hiddenColumnMask(d),
		cursor: min(max(0, m.explorerColCursor), len(d.cols)-1),
	}
	if m.colPickerState.hidden == nil {
		m.colPickerState.hidden = make([]bool, len(d.cols))
	}
	m.modal = modalColPicker
	return m, nil, true
}

// applyColumnPicker stores the picked columns for this table and session.
func (m *dashboardModel) applyColumnPicker() {
	st := m.colPickerState
	d := m.tableDetail
	if d == nil {
		return
	}
	for i := range st.cols {
		key := m.gridColKey(d.tableName, st.cols[i].name)
		if i >= len(st.hidden) || !st.hidden[i] {
			delete(m.gridHidden, key)
		} else {
			m.gridHidden[key] = true
		}
	}
	m.ensureColumnVisible()
}

func (m dashboardModel) handleColPickerKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	st := m.colPickerState
	switch msg.String() {
	case "esc", "q", "enter":
		m.colPickerState = st
		m.applyColumnPicker()
		m.modal = modalNone
		return m, nil
	case "up", "k":
		st.cursor = max(0, st.cursor-1)
	case "down", "j":
		st.cursor = min(len(st.cols)-1, st.cursor+1)
	case " ", "x":
		st.hidden[st.cursor] = !st.hidden[st.cursor]
	case "a":
		anyHidden := slices.Contains(st.hidden, true)
		for i := range st.hidden {
			st.hidden[i] = !anyHidden && i != st.cursor
		}
	}
	m.colPickerState = st
	return m, nil
}

func renderColPickerModal(st colPickerState, width, height int) string {
	w := min(60, max(40, width-8))
	innerW := max(20, w-6)
	shown := 0
	for _, hidden := range st.hidden {
		if !hidden {
			shown++
		}
	}

	var b strings.Builder
	start, end := visibleWindow(len(st.cols), st.cursor, clampInt(height-9, 3, 14))
	b.WriteString(styleModalTitle.Render(fmt.Sprintf("Columns: %d of %d shown", shown, len(st.cols))) + scrollWindowIndicator(start, end, len(st.cols)) + "\n\n")
	for i := start; i < end; i++ {
		mark := " "
		if !st.hidden[i] {
			mark = "x"
		}
		line := "[" + mark + "] " + st.cols[i].name
		line = ansi.Truncate(line, max(10, innerW-22), "…")
		line += "  " + styleGridSecondary.Render(ansi.Truncate(st.cols[i].dataType, 18, "…"))
		if i == st.cursor {
			b.WriteString(styleSelectedRow.Width(innerW).Render("▸ "+line) + "\n")
		} else {
			b.WriteString("  " + line + "\n")
		}
	}
	b.WriteString("\n" + renderKeycapHints([]keyHint{
		{key: "↑/↓", label: "select"},
		{key: "Space", label: "show or hide"},
		{key: "a", label: "all or one"},
		{key: "Esc", label: "apply"},
	}))
	return styleModal.Width(w).Render(b.String())
}

// --- Delete row ---

type rowDeleteState struct {
	table   string
	rowNum  int
	summary string
	keyless bool
	stmt    rowStatement
}

func (m dashboardModel) askDeleteRow() (tea.Model, tea.Cmd, bool) {
	d := m.tableDetail
	sel := m.selected()
	if d == nil || d.readonly != "" || sel == nil || !sel.running || m.busy != "" || len(d.rows) == 0 {
		return m, nil, true
	}
	rowIdx := min(max(0, m.explorerRowCursor), len(d.rows)-1)
	row := d.rows[rowIdx]
	key, all := rowAddress(d, row)

	var parts []string
	for _, j := range key[:min(3, len(key))] {
		parts = append(parts, d.cols[j].name+" = "+cellText(&d.cols[j], row[j]))
	}
	if len(key) > 3 {
		parts = append(parts, "…")
	}
	m.rowDeleteState = rowDeleteState{
		table:   d.tableName,
		rowNum:  d.page*max(1, d.pageSize) + rowIdx + 1,
		summary: strings.Join(parts, ", "),
		keyless: all,
		stmt:    buildRowDelete(sel.db.Provider, d.tableName, d.cols, key, all, row),
	}
	m.confirmMode = "deleteRow"
	return m, nil, true
}

func renderDeleteRowModal(st rowDeleteState, width int) string {
	w := min(68, max(44, width-8))
	var b strings.Builder
	b.WriteString(styleModalTitleDanger.Render("Delete row from '"+st.table+"'") + "\n\n")
	b.WriteString(styleMutedText.Render(ansi.Truncate(fmt.Sprintf("Row %d: %s", st.rowNum, st.summary), max(12, w-8), "…")) + "\n\n")
	if st.keyless {
		b.WriteString(styleWarningText.Render("This table has no primary or unique key. Every row identical to this one will be deleted.") + "\n\n")
	}
	b.WriteString(styleMutedText.Render("This cannot be undone. No snapshot is taken first.\n"))
	b.WriteString("\n" + renderKeycapHints([]keyHint{
		{key: "y", label: "delete row"},
		{key: "n / Esc", label: "cancel"},
	}))
	return styleModalDanger.Width(w).Render(b.String())
}

// --- Row writes and exports ---

type msgRowWritten struct {
	table   string
	result  *rowWriteResult
	err     error
	keyless bool
	editor  bool // came from the row editor, which stays open on failure
}

func rowWriteCmd(db *state.Database, stmt rowStatement, table string, keyless, editor bool) tea.Cmd {
	return func() tea.Msg {
		res, err := execRowStatement(context.Background(), db, stmt)
		return msgRowWritten{table: table, result: res, err: err, keyless: keyless, editor: editor}
	}
}

type msgGridExported struct {
	path string
	rows int64
	err  error
}

func exportGridCmd(db *state.Database, d *tableDetail, format, path string) tea.Cmd {
	return func() tea.Msg {
		rows, absPath, err := exportGridRows(context.Background(), db, d, format, path)
		return msgGridExported{path: absPath, rows: rows, err: err}
	}
}

func shortError(err error) string {
	return ansi.Truncate(strings.ReplaceAll(err.Error(), "\n", " "), 240, "…")
}

// describeRowWrite turns a write result into its toast: an error when the
// addressed row was gone, the row count when more than one row was hit.
func describeRowWrite(res *rowWriteResult, table string, keyless bool) (string, bool) {
	switch res.op {
	case "insert":
		return fmt.Sprintf("Inserted 1 row into %s", table), false
	case "delete":
		switch {
		case res.missing:
			return fmt.Sprintf("0 rows deleted from %s: the row changed or was removed since it was loaded", table), true
		case res.affected > 1:
			return fmt.Sprintf("Deleted %d rows from %s: no key, so every identical row was deleted", res.affected, table), false
		}
		return fmt.Sprintf("Deleted 1 row from %s", table), false
	default:
		switch {
		case res.missing:
			return fmt.Sprintf("0 rows updated in %s: the row changed or was removed since it was loaded", table), true
		case res.noop:
			return fmt.Sprintf("No change to %s: the row already holds these values", table), false
		case res.affected > 1 && keyless:
			return fmt.Sprintf("Updated %d rows in %s: no key, so every identical row was updated", res.affected, table), false
		case res.affected > 1:
			return fmt.Sprintf("Updated %d rows in %s: the key matched several rows", res.affected, table), false
		}
		return fmt.Sprintf("Updated 1 row in %s", table), false
	}
}

func (m dashboardModel) handleRowWritten(msg msgRowWritten) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		text := "Write failed: " + shortError(msg.err)
		if msg.editor && m.modal == modalRowEditor {
			m.rowEditorState.saving = false
			m.rowEditorState.errMsg = text
			return m, nil
		}
		m.appendActivity(activityEntry{kind: "error", text: text})
		return m, m.setToast(text, true)
	}
	if msg.editor {
		m.modal = modalNone
	}
	text, isErr := describeRowWrite(msg.result, msg.table, msg.keyless)
	kind := "done"
	if isErr {
		kind = "error"
	}
	m.appendActivity(activityEntry{kind: kind, text: text})
	cmds := []tea.Cmd{m.setToast(text, isErr)}
	if m.activeTab == 2 && m.selectedTable == msg.table && m.tableDetail != nil {
		// the page stays where it was; the cursor index is kept and clamped on load
		m.busy = fmt.Sprintf("Reloading '%s'...", msg.table)
		cmds = append(cmds, m.spinner.Tick, loadTableDetailWithOptsCmd(m.selected().db, msg.table, m.explorerOpts, m.tableSchema))
	}
	return m, tea.Batch(cmds...)
}

func (m dashboardModel) handleGridExported(msg msgGridExported) (tea.Model, tea.Cmd) {
	m.clearBusy()
	if msg.err != nil {
		text := "Export failed: " + shortError(msg.err)
		m.appendActivity(activityEntry{kind: "error", text: text})
		return m, m.setToast(text, true)
	}
	text := fmt.Sprintf("Exported %d rows to %s", msg.rows, msg.path)
	m.appendActivity(activityEntry{kind: "done", text: text})
	return m, m.setToast(text, false)
}

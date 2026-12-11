package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/iqbalmu/xmdb/internal/service"
	"github.com/iqbalmu/xmdb/internal/state"
)

type modalKind int

const (
	modalNone modalKind = iota
	modalHelp
	modalBackup
	modalRestore
	modalCreate
	modalClone
	modalExport
	modalSnapshots
	modalDoctor
	modalEditDB
	modalSaveQuery
	modalSnippets
	modalPalette
	modalActivityLog
	modalRowEditor
	modalFieldEditor
	modalCopyMenu
	modalColPicker
)

type exportModalState struct {
	format string // "csv" or "json"
	grid   bool   // exporting the open table's rows instead of the query result
	input  textinput.Model
	errMsg string
}

// newExportModalState prepares an export of the query result, or of the open
// table when tableName is set.
func newExportModalState(dbName, tableName string) exportModalState {
	ti := textinput.New()
	ti.CharLimit = 256
	ti.Width = 48
	subject := dbName
	if tableName != "" {
		subject = dbName + "_" + strings.Map(func(r rune) rune {
			if r == '.' || r == '/' || r == '\\' || r == ' ' {
				return '_'
			}
			return r
		}, tableName)
	}
	ti.SetValue(fmt.Sprintf("export_%s_%s.csv", subject, time.Now().Format("20060102_150405")))
	ti.Focus()
	return exportModalState{
		format: "csv",
		grid:   tableName != "",
		input:  ti,
	}
}

func (s *exportModalState) toggleFormat() {
	val := strings.TrimSpace(s.input.Value())
	if s.format == "csv" {
		s.format = "json"
		if strings.HasSuffix(strings.ToLower(val), ".csv") {
			s.input.SetValue(val[:len(val)-4] + ".json")
		}
	} else {
		s.format = "csv"
		if strings.HasSuffix(strings.ToLower(val), ".json") {
			s.input.SetValue(val[:len(val)-5] + ".csv")
		}
	}
	s.errMsg = ""
}

type cloneModalState struct {
	input  textinput.Model
	errMsg string
}

func newCloneModalState(sourceName string) cloneModalState {
	ti := textinput.New()
	ti.CharLimit = 50
	ti.Width = 44
	ti.SetValue(sourceName + "_copy")
	ti.Focus()
	return cloneModalState{input: ti}
}

type restoreModalState struct {
	files      []string
	cursor     int
	customMode bool
	input      textinput.Model
	confirming string // selected file path awaiting 'y' confirmation
	errMsg     string
}

func newBackupInput(dbName string) textinput.Model {
	ti := textinput.New()
	ti.CharLimit = 256
	ti.Width = 48
	ti.SetValue(fmt.Sprintf("backup_%s_%s.sql", dbName, time.Now().Format("20060102_150405")))
	ti.Focus()
	return ti
}

func newRestoreModalState() restoreModalState {
	ti := textinput.New()
	ti.Placeholder = "/path/to/backup.sql"
	ti.CharLimit = 256
	ti.Width = 48

	files := listSQLFiles(".")
	return restoreModalState{
		files:      files,
		customMode: len(files) == 0,
		input:      ti,
	}
}

func listSQLFiles(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if strings.EqualFold(filepath.Ext(e.Name()), ".sql") {
			out = append(out, e.Name())
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] > out[j] })
	return out
}

func renderHelpModal(width int) string {
	w := min(74, max(48, width-8))
	sections := []struct {
		title string
		items [][2]string
	}{
		{
			title: "Navigation & Layout",
			items: [][2]string{
				{"↑/k, ↓/j", "Move selection / scroll"},
				{"1 / 2", "Focus Sidebar / Right pane (Esc returns to Sidebar)"},
				{"Tab / Shift+Tab", "Cycle Right pane tab (Info/Logs/Tables/Query)"},
				{"Enter / Space", "Expand/collapse group (or inspect table)"},
				{"/", "Filter databases (Left) or search logs (Logs)"},
			},
		},
		{
			title: "Database & Group Actions",
			items: [][2]string{
				{"s", "Start/stop selected database (or entire group)"},
				{"n", "Create new database (Postgres/MySQL/MariaDB/Redis/Valkey/Mongo)"},
				{"S", "Open Snapshots modal (create, rollback, delete, clone)"},
				{"E", "Edit database (rename / move group) or EXPLAIN (Query tab)"},
				{"D", "Open Doctor diagnostics & quick-fix overlay"},
				{"C", "Clone selected database"},
				{"x", "Open interactive shell"},
				{"b / L", "Backup / Restore database"},
				{"c / p", "Copy connection string / Toggle password"},
				{"R / d", "Reset (wipe data) / Remove database"},
				{"Ctrl+P", "Open Command Palette"},
			},
		},
		{
			title: "Data Grid, Logs & Query",
			items: [][2]string{
				{"↑↓←→ / hjkl", "Data grid: move the cell cursor"},
				{"i", "Edit the active cell inline (Enter save, Tab next, Esc cancel)"},
				{"Enter / e", "Open row in the Row Editor / edit it"},
				{"n / p / d", "New row / Duplicate row / Delete row"},
				{"c / g / E", "Copy cell or row / Open FK table / Export rows"},
				{"o / - + / f", "Sort column / Page size / Visible columns"},
				{", / .", "Previous / Next page in the data grid"},
				{"Ctrl+S / Ctrl+N", "Row Editor: save / toggle NULL"},
				{"Ctrl+X / Ctrl+O", "Row Editor: edit a field as lines / show the whole statement"},
				{"⏎ ⇥ ␍", "Line break, tab or carriage return inside a value"},
				{"W", "Filter the open table (WHERE clause / Mongo JSON)"},
				{"v / f", "Tables list: diagram vs list / toggle fields"},
				{"Arrows", "ERD diagram: select a table (Enter explores it)"},
				{"Shift+Arrows", "ERD diagram: pan canvas (0 resets the view)"},
				{"Q", "Query selected table/key/collection in Query tab"},
				{"i / Enter", "Focus Query/Console editor (Ctrl+R/F5 run, ↑/↓ history)"},
				{"Ctrl+S / Ctrl+O", "Save query snippet / Open saved snippets picker"},
				{"E (Query tab)", "Run EXPLAIN / EXPLAIN ANALYZE on active SQL query"},
				{"e / c", "Export CSV/JSON or copy result (Query tab)"},
				{"r / ? / q", "Refresh / Toggle help / Quit"},
			},
		},
	}

	var b strings.Builder
	b.WriteString(styleModalTitle.Render("xmdb Keyboard Shortcuts") + "\n\n")
	for _, sec := range sections {
		b.WriteString(lipgloss.NewStyle().Bold(true).Foreground(colorAccent).Render(sec.title) + "\n")
		for _, it := range sec.items {
			k := lipgloss.NewStyle().Bold(true).Foreground(colorPrimary).Width(16).Render(it[0])
			b.WriteString("  " + k + it[1] + "\n")
		}
		b.WriteString("\n")
	}
	b.WriteString(renderKeycapHints([]keyHint{{key: "? / Esc", label: "close"}}))
	return styleModal.Width(w).Render(b.String())
}

func renderBackupModal(dbName string, input textinput.Model, width int) string {
	w := min(64, max(44, width-8))
	var b strings.Builder
	b.WriteString(styleModalTitle.Render(fmt.Sprintf("Backup '%s'", dbName)) + "\n\n")
	b.WriteString("Output SQL file path:\n")
	b.WriteString(input.View() + "\n\n")
	b.WriteString(renderKeycapHints([]keyHint{{key: "Enter", label: "start backup"}, {key: "Esc", label: "cancel"}}))
	return styleModal.Width(w).Render(b.String())
}

func renderCloneModal(sourceName string, st cloneModalState, width int) string {
	w := min(64, max(44, width-8))
	var b strings.Builder
	b.WriteString(styleModalTitle.Render(fmt.Sprintf("Clone '%s'", sourceName)) + "\n\n")
	b.WriteString("Target database name (inherits provider, version, group; auto-picks free port):\n")
	b.WriteString(st.input.View() + "\n")
	if st.errMsg != "" {
		b.WriteString(styleErrorText.Render(st.errMsg) + "\n")
	}
	b.WriteString("\n" + renderKeycapHints([]keyHint{{key: "Enter", label: "start clone"}, {key: "Esc", label: "cancel"}}))
	return styleModal.Width(w).Render(b.String())
}

func renderExportModal(dbName string, st exportModalState, width int) string {
	w := min(68, max(46, width-8))
	var b strings.Builder
	if st.grid {
		b.WriteString(styleModalTitle.Render(fmt.Sprintf("Export Table Rows (%s)", dbName)) + "\n\n")
		b.WriteString(styleGridSecondary.Render("Every row that matches the current filter and sort.") + "\n\n")
	} else {
		b.WriteString(styleModalTitle.Render(fmt.Sprintf("Export Query Result (%s)", dbName)) + "\n\n")
	}

	csvPill := stylePillMuted.Render("CSV")
	jsonPill := stylePillMuted.Render("JSON")
	if st.format == "csv" {
		csvPill = stylePillActive.Render("▸ CSV")
	} else {
		jsonPill = stylePillActive.Render("▸ JSON")
	}
	b.WriteString("Format: " + csvPill + "  " + jsonPill + "\n\n")
	b.WriteString("Output file path:\n")
	b.WriteString(st.input.View() + "\n")
	if st.errMsg != "" {
		b.WriteString(styleErrorText.Render(st.errMsg) + "\n")
	}
	b.WriteString("\n" + renderKeycapHints([]keyHint{
		{key: "Tab", label: "switch format"},
		{key: "Enter", label: "export"},
		{key: "Esc", label: "cancel"},
	}))
	return styleModal.Width(w).Render(b.String())
}

func renderRestoreModal(dbName string, st restoreModalState, width int) string {
	w := min(68, max(46, width-8))
	var b strings.Builder

	if st.confirming != "" {
		b.WriteString(styleModalTitleWarning.Render(fmt.Sprintf("Restore '%s'", dbName)) + "\n\n")
		b.WriteString(styleWarningText.Render("WARNING: This will overwrite existing data in '"+dbName+"'.") + "\n\n")
		b.WriteString(styleMutedText.Render("  • File: ") + st.confirming + "\n")
		b.WriteString(styleMutedText.Render("  • A safety auto-snapshot will be saved before restoring\n\n"))
		b.WriteString(renderKeycapHints([]keyHint{
			{key: "y", label: "confirm restore"},
			{key: "n / Esc", label: "cancel"},
		}))
		return styleModalWarning.Width(w).Render(b.String())
	}

	b.WriteString(styleModalTitle.Render(fmt.Sprintf("Restore '%s'", dbName)) + "\n\n")

	if st.customMode {
		b.WriteString("Enter path to .sql backup file:\n")
		b.WriteString(st.input.View() + "\n")
		if st.errMsg != "" {
			b.WriteString(styleErrorText.Render(st.errMsg) + "\n")
		}
		b.WriteString("\n")
		hints := []keyHint{{key: "Enter", label: "select"}}
		if len(st.files) > 0 {
			hints = append(hints, keyHint{key: "Tab", label: "pick from list"})
		}
		hints = append(hints, keyHint{key: "Esc", label: "cancel"})
		b.WriteString(renderKeycapHints(hints))
		return styleModal.Width(w).Render(b.String())
	}

	start, end := visibleWindow(len(st.files), st.cursor, 10)
	b.WriteString("Select a .sql file in current directory:" + scrollWindowIndicator(start, end, len(st.files)) + "\n\n")
	for i := start; i < end; i++ {
		line := st.files[i]
		if i == st.cursor {
			b.WriteString(styleSelectedRow.Width(w-6).Render("▸ "+line) + "\n")
		} else {
			b.WriteString("  " + line + "\n")
		}
	}
	if st.errMsg != "" {
		b.WriteString("\n" + styleErrorText.Render(st.errMsg) + "\n")
	}
	b.WriteString("\n" + renderKeycapHints([]keyHint{
		{key: "↑/↓", label: "select"},
		{key: "Enter", label: "restore"},
		{key: "t", label: "type path"},
		{key: "Esc", label: "cancel"},
	}))
	return styleModal.Width(w).Render(b.String())
}

func (m dashboardModel) updateModalKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.modal == modalActivityLog {
		return handleActivityLogKey(m, msg)
	}
	if m.modal >= modalSnapshots {
		return m.updatePowerModalKey(msg)
	}
	switch m.modal {
	case modalHelp:
		if msg.String() == "?" || msg.String() == "esc" || msg.String() == "q" || msg.String() == "enter" {
			m.modal = modalNone
		}
		return m, nil

	case modalBackup:
		switch msg.String() {
		case "esc":
			m.modal = modalNone
			return m, m.setToast("Backup cancelled", false)
		case "enter":
			sel := m.selected()
			outPath := strings.TrimSpace(m.backupInput.Value())
			m.modal = modalNone
			if sel == nil || outPath == "" {
				return m, m.setToast("Backup path cannot be empty", true)
			}
			m.startBusy(fmt.Sprintf("Backing up '%s'...", sel.db.Name))
			return m, tea.Batch(m.spinner.Tick, backupDBCmd(m.runtimeMode, sel.db.Name, outPath, m.progressCh))
		}
		var cmd tea.Cmd
		m.backupInput, cmd = m.backupInput.Update(msg)
		return m, cmd

	case modalRestore:
		if m.restoreState.confirming != "" {
			path := m.restoreState.confirming
			m.restoreState.confirming = ""
			if strings.ToLower(msg.String()) == "y" {
				sel := m.selected()
				m.modal = modalNone
				if sel != nil {
					m.startBusy(fmt.Sprintf("Restoring '%s'...", sel.db.Name))
					return m, tea.Batch(m.spinner.Tick, restoreDBCmd(m.runtimeMode, sel.db.Name, path, m.progressCh))
				}
				return m, nil
			}
			return m, nil
		}

		if m.restoreState.customMode {
			switch msg.String() {
			case "esc":
				m.modal = modalNone
				return m, m.setToast("Restore cancelled", false)
			case "tab":
				if len(m.restoreState.files) > 0 {
					m.restoreState.customMode = false
					m.restoreState.input.Blur()
					m.restoreState.errMsg = ""
				}
				return m, nil
			case "enter":
				p := strings.TrimSpace(m.restoreState.input.Value())
				if p == "" {
					m.restoreState.errMsg = "Please enter a file path"
					return m, nil
				}
				if _, err := os.Stat(p); err != nil {
					m.restoreState.errMsg = fmt.Sprintf("File not found: %s", p)
					return m, nil
				}
				m.restoreState.errMsg = ""
				m.restoreState.confirming = p
				return m, nil
			}
			var cmd tea.Cmd
			m.restoreState.input, cmd = m.restoreState.input.Update(msg)
			return m, cmd
		}

		switch msg.String() {
		case "esc":
			m.modal = modalNone
			return m, m.setToast("Restore cancelled", false)
		case "t":
			m.restoreState.customMode = true
			m.restoreState.input.Focus()
			return m, textinput.Blink
		case "up", "k":
			if m.restoreState.cursor > 0 {
				m.restoreState.cursor--
			}
			return m, nil
		case "down", "j":
			if m.restoreState.cursor < len(m.restoreState.files)-1 {
				m.restoreState.cursor++
			}
			return m, nil
		case "enter":
			if len(m.restoreState.files) > 0 {
				m.restoreState.confirming = m.restoreState.files[m.restoreState.cursor]
			}
			return m, nil
		}
		return m, nil

	case modalCreate:
		if m.createWizard == nil {
			m.modal = modalNone
			return m, nil
		}
		next, cmd := m.createWizard.Update(msg)
		cm := next.(createModel)
		m.createWizard = &cm
		if cm.quit {
			m.modal = modalNone
			m.createWizard = nil
			return m, m.setToast("Create cancelled", false)
		}
		if cm.done {
			opts := service.CreateOptions{
				Name:         cm.dbName,
				Provider:     cm.provider,
				Preset:       cm.preset,
				Version:      cm.version,
				Port:         cm.port,
				Group:        cm.group,
				RootPassword: cm.rootPassword,
				CreateUser:   cm.createUser,
				Username:     cm.username,
				UserPassword: cm.userPassword,
				WithVolume:   true,
				SeedPath:     cm.seedPath,
			}
			m.modal = modalNone
			m.createWizard = nil
			m.startBusy(fmt.Sprintf("Creating '%s' (%s)...", opts.Name, opts.Provider))
			return m, tea.Batch(m.spinner.Tick, createDBCmd(m.runtimeMode, opts, m.progressCh))
		}
		return m, cmd

	case modalClone:
		switch msg.String() {
		case "esc":
			m.modal = modalNone
			return m, m.setToast("Clone cancelled", false)
		case "enter":
			sel := m.selected()
			targetName := strings.TrimSpace(m.cloneState.input.Value())
			if sel == nil {
				m.modal = modalNone
				return m, nil
			}
			stateMgr, err := state.NewManager()
			if err != nil {
				m.cloneState.errMsg = err.Error()
				return m, nil
			}
			if err := service.DBNameValidator(stateMgr)(targetName); err != nil {
				m.cloneState.errMsg = err.Error()
				return m, nil
			}
			m.modal = modalNone
			m.startBusy(fmt.Sprintf("Cloning '%s' -> '%s'...", sel.db.Name, targetName))
			return m, tea.Batch(m.spinner.Tick, cloneDBCmd(m.runtimeMode, service.CloneOptions{
				SourceName: sel.db.Name,
				TargetName: targetName,
				WithVolume: true,
			}, m.progressCh))
		}
		var cmd tea.Cmd
		m.cloneState.input, cmd = m.cloneState.input.Update(msg)
		m.cloneState.errMsg = ""
		return m, cmd

	case modalExport:
		switch msg.String() {
		case "esc":
			m.modal = modalNone
			return m, m.setToast("Export cancelled", false)
		case "tab", "left", "right":
			m.exportState.toggleFormat()
			return m, nil
		case "enter":
			outPath := strings.TrimSpace(m.exportState.input.Value())
			if m.exportState.grid {
				sel := m.selected()
				if sel == nil || m.tableDetail == nil {
					m.exportState.errMsg = "Nothing to export"
					return m, nil
				}
				m.modal = modalNone
				m.startBusy(fmt.Sprintf("Exporting '%s'...", m.tableDetail.tableName))
				return m, tea.Batch(m.spinner.Tick, exportGridCmd(sel.db, m.tableDetail, m.exportState.format, outPath))
			}
			absPath, err := exportQueryResult(m.queryResult, m.exportState.format, outPath)
			if err != nil {
				m.exportState.errMsg = err.Error()
				return m, nil
			}
			m.modal = modalNone
			return m, m.setToast(fmt.Sprintf("Exported %s to %s", strings.ToUpper(m.exportState.format), absPath), false)
		}
		var cmd tea.Cmd
		m.exportState.input, cmd = m.exportState.input.Update(msg)
		m.exportState.errMsg = ""
		return m, cmd

	case modalActivityLog:
		return handleActivityLogKey(m, msg)
	}
	return m, nil
}

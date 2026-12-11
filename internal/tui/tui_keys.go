package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/atotto/clipboard"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/iqbalmu/xmdb/internal/providers"
	"github.com/iqbalmu/xmdb/internal/state"
)

func (m dashboardModel) handleKeyMsg(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// Modal takes priority
	if m.modal != modalNone {
		return m.updateModalKey(msg)
	}

	// Confirmation prompt
	if m.confirmMode != "" {
		return m.handleConfirmKey(msg)
	}

	// Left-pane filter input
	if m.filtering {
		return m.handleFilterInputKey(msg)
	}

	// Right-pane log search input
	if m.logSearching {
		return m.handleLogSearchKey(msg)
	}

	// Right-pane table filter active
	if m.focusPane == 1 && m.activeTab == 2 && m.tableFiltering {
		return m.handleTableFilterKey(msg)
	}

	// Right-pane Data Explorer filter input
	if m.focusPane == 1 && m.activeTab == 2 && m.selectedTable != "" && m.explorerFiltering {
		return m.handleExplorerFilterInputKey(msg)
	}

	// Right-pane Query input focused
	if m.focusPane == 1 && m.activeTab == 3 && m.queryInput.Focused() {
		return m.handleQueryInputKey(msg)
	}

	// Inline cell editor owns every key until it is committed or cancelled.
	if m.cellEdit.active {
		return m.handleCellEditKey(msg)
	}

	return m.handleNormalKey(msg)
}

func (m dashboardModel) handleConfirmKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	sel := m.selected()
	mode := m.confirmMode
	m.confirmMode = ""
	if strings.ToLower(msg.String()) == "y" && sel != nil {
		if mode == "remove" {
			m.busy = fmt.Sprintf("Removing '%s'...", sel.db.Name)
			return m, tea.Batch(m.spinner.Tick, removeDBCmd(m.runtimeMode, *sel))
		}
		if mode == "reset" {
			m.startBusy(fmt.Sprintf("Resetting '%s'...", sel.db.Name))
			return m, tea.Batch(m.spinner.Tick, resetDBCmd(m.runtimeMode, *sel, m.progressCh))
		}
		if mode == "deleteRow" {
			st := m.rowDeleteState
			m.busy = fmt.Sprintf("Deleting from '%s'...", st.table)
			return m, tea.Batch(m.spinner.Tick, rowWriteCmd(sel.db, st.stmt, st.table, st.keyless, false))
		}
	}
	return m, m.setToast("Cancelled", false)
}

func (m dashboardModel) handleFilterInputKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.filtering = false
		m.filterInput.SetValue("")
		m.filterInput.Blur()
		m.applyFilter()
		return m, m.startLoadDetail()
	case "enter":
		m.filtering = false
		m.filterInput.Blur()
		return m, m.startLoadDetail()
	}
	var cmd tea.Cmd
	m.filterInput, cmd = m.filterInput.Update(msg)
	m.applyFilter()
	return m, cmd
}

func (m dashboardModel) handleLogSearchKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.logSearching = false
		m.logSearchInput.SetValue("")
		m.logSearchQuery = ""
		m.logSearchInput.Blur()
		m.refreshLogsViewport()
		return m, nil
	case "enter":
		m.logSearching = false
		m.logSearchInput.Blur()
		m.logSearchQuery = m.logSearchInput.Value()
		m.logMatchCurrent = 0
		m.refreshLogsViewport()
		if len(m.logMatchLines) > 0 {
			m.logsVP.SetYOffset(max(0, m.logMatchLines[0]-2))
		}
		return m, nil
	}
	var cmd tea.Cmd
	m.logSearchInput, cmd = m.logSearchInput.Update(msg)
	m.logSearchQuery = m.logSearchInput.Value()
	m.refreshLogsViewport()
	return m, cmd
}

func (m dashboardModel) handleTableFilterKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.tableFiltering = false
		m.tableFilterInput.Blur()
		m.tableFilterInput.SetValue("")
		m.tableCursor = 0
		m.renderTableOverviewToVP()
		return m, nil
	case "enter":
		m.tableFiltering = false
		m.tableFilterInput.Blur()
		m.renderTableOverviewToVP()
		return m, nil
	}
	var cmd tea.Cmd
	m.tableFilterInput, cmd = m.tableFilterInput.Update(msg)
	vis := m.visibleTables()
	if m.tableCursor >= len(vis) {
		m.tableCursor = max(0, len(vis)-1)
	}
	m.renderTableOverviewToVP()
	return m, cmd
}

func (m dashboardModel) handleExplorerFilterInputKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.explorerFiltering = false
		m.explorerFilterInput.Blur()
		m.explorerFilterInput.SetValue(m.explorerOpts.Filter)
		return m, nil
	case "enter":
		m.explorerFiltering = false
		m.explorerFilterInput.Blur()
		m.explorerOpts.Filter = strings.TrimSpace(m.explorerFilterInput.Value())
		m.explorerOpts.Page = 0
		m.explorerRowCursor = 0
		m.gridVOffset = 0
		if sel := m.selected(); sel != nil && sel.running {
			m.busy = fmt.Sprintf("Filtering '%s'...", m.selectedTable)
			return m, tea.Batch(m.spinner.Tick, loadTableDetailWithOptsCmd(sel.db, m.selectedTable, m.explorerOpts, m.tableSchema))
		}
		return m, nil
	}
	var cmd tea.Cmd
	m.explorerFilterInput, cmd = m.explorerFilterInput.Update(msg)
	return m, cmd
}

func (m dashboardModel) handleQueryInputKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	prevHistory := func() {
		if len(m.queryHistory) > 0 {
			if m.queryHistIdx == -1 {
				m.queryDraft = m.queryInput.Value()
				m.queryHistIdx = len(m.queryHistory) - 1
			} else if m.queryHistIdx > 0 {
				m.queryHistIdx--
			}
			m.queryInput.SetValue(m.queryHistory[m.queryHistIdx])
			m.queryInput.CursorEnd()
		}
	}
	nextHistory := func() {
		if m.queryHistIdx != -1 {
			if m.queryHistIdx < len(m.queryHistory)-1 {
				m.queryHistIdx++
				m.queryInput.SetValue(m.queryHistory[m.queryHistIdx])
			} else {
				m.queryHistIdx = -1
				m.queryInput.SetValue(m.queryDraft)
			}
			m.queryInput.CursorEnd()
		}
	}

	switch msg.String() {
	case "esc":
		m.queryInput.Blur()
		return m, nil
	case "ctrl+s":
		if strings.TrimSpace(m.queryInput.Value()) == "" {
			return m, m.setToast("Write a query before saving", true)
		}
		m.saveQueryState = newSaveQueryModalState()
		m.modal = modalSaveQuery
		return m, textinput.Blink
	case "ctrl+o":
		provName := ""
		if sel := m.selected(); sel != nil {
			provName = sel.db.Provider
		}
		m.snippetsState = snippetsModalState{
			items: filterSavedQueries(m.savedQueries, provName, ""),
		}
		m.modal = modalSnippets
		return m, nil
	case "ctrl+p", "alt+up":
		prevHistory()
		return m, nil
	case "ctrl+n", "alt+down":
		nextHistory()
		return m, nil
	case "up":
		if m.queryInput.Line() == 0 && (m.queryInput.LineCount() <= 1 || m.queryHistIdx != -1) {
			prevHistory()
			return m, nil
		}
	case "down":
		if m.queryInput.Line() == m.queryInput.LineCount()-1 && m.queryHistIdx != -1 {
			nextHistory()
			return m, nil
		}
	case "ctrl+r", "f5", "alt+enter":
		sel := m.selected()
		q := strings.TrimSpace(m.queryInput.Value())
		if sel == nil || !sel.running {
			return m, m.setToast("Database must be running to execute SQL", true)
		}
		if q == "" {
			return m, nil
		}
		m.queryHistory = recordQueryHistory(m.queryHistory, q)
		_ = saveQueryHistory(m.queryHistory)
		m.queryHistIdx = -1
		m.queryDraft = ""
		m.queryLoading = true
		m.busy = "Running query..."
		return m, tea.Batch(m.spinner.Tick, runQuickSQLCmd(m.runtimeMode, sel.db, q))
	}
	m.queryHistIdx = -1
	var cmd tea.Cmd
	m.queryInput, cmd = m.queryInput.Update(msg)
	return m, cmd
}

func (m dashboardModel) handleNormalKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if model, cmd, handled := m.handleGlobalKey(msg); handled {
		return model, cmd
	}
	if model, cmd, handled := m.handleHelpKey(msg); handled {
		return model, cmd
	}
	if model, cmd, handled := m.handleCreateKey(msg); handled {
		return model, cmd
	}
	if model, cmd, handled := m.handleSidebarKey(msg); handled {
		return model, cmd
	}
	// ERD keys come before pane/tab handling: in diagram mode the arrow keys
	// walk the drawn grid, so they must not fall through to pane switching.
	if model, cmd, handled := m.handleERDKey(msg); handled {
		return model, cmd
	}
	if model, cmd, handled := m.handlePaneTabKey(msg); handled {
		return model, cmd
	}
	if model, cmd, handled := m.handleFilterKey(msg); handled {
		return model, cmd
	}
	if model, cmd, handled := m.handleCursorKey(msg); handled {
		return model, cmd
	}
	if model, cmd, handled := m.handleExplorerKey(msg); handled {
		return model, cmd
	}
	if model, cmd, handled := m.handleQueryKey(msg); handled {
		return model, cmd
	}
	if model, cmd, handled := m.handleCopyKey(msg); handled {
		return model, cmd
	}
	if model, cmd, handled := m.handleLogsKey(msg); handled {
		return model, cmd
	}
	if model, cmd, handled := m.handleEnterKey(msg); handled {
		return model, cmd
	}
	return m, nil
}

func (m dashboardModel) handleGlobalKey(msg tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	switch msg.String() {
	case "ctrl+c", "q":
		return m, tea.Quit, true

	case "ctrl+p":
		m.paletteState = newPaletteModalState()
		m.modal = modalPalette
		return m, textinput.Blink, true

	case "S":
		if sel := m.selected(); sel != nil && m.busy == "" {
			m.snapshotState = newSnapshotModalState(sel.db.Name)
			m.modal = modalSnapshots
			return m, loadSnapshotsCmd(sel.db.Name), true
		}

	case "D":
		if m.busy == "" {
			m.doctorState = doctorModalState{loading: true}
			m.modal = modalDoctor
			return m, runDoctorCmd(m.runtimeMode), true
		}

	case "r":
		m.busy = "Refreshing..."
		return m, tea.Batch(m.spinner.Tick, loadDatabasesCmd(m.runtimeMode)), true

	case "a":
		m.openActivityModal()
		return m, nil, true
	}
	return m, nil, false
}

func (m dashboardModel) handleHelpKey(msg tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	switch msg.String() {
	case "?":
		m.modal = modalHelp
		return m, nil, true
	}
	return m, nil, false
}

func (m dashboardModel) handleCreateKey(msg tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	if msg.String() != "n" {
		return m, nil, false
	}
	if m.focusPane == 1 {
		if m.activeTab == 1 && m.logSearchQuery != "" && len(m.logMatchLines) > 0 {
			m.logMatchCurrent = (m.logMatchCurrent + 1) % len(m.logMatchLines)
			m.logsVP.SetYOffset(max(0, m.logMatchLines[m.logMatchCurrent]-2))
		}
		if m.gridViewActive() {
			// the data grid takes 'n' for a new row
			return m, nil, false
		}
		return m, nil, true
	}
	stateMgr, err := state.NewManager()
	if err != nil {
		return m, m.setToast(err.Error(), true), true
	}
	cm := newCreateModel(stateMgr)
	m.createWizard = &cm
	m.modal = modalCreate
	return m, textinput.Blink, true
}

func (m dashboardModel) handleSidebarKey(msg tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	switch msg.String() {
	case "s":
		if m.focusPane != 0 || m.busy != "" {
			return m, nil, true
		}
		if row := m.selectedRow(); row != nil && row.isGroup {
			entries := m.groupEntries(row.group)
			if len(entries) > 0 {
				m.busy = fmt.Sprintf("Toggling group '%s'...", row.group)
				return m, tea.Batch(m.spinner.Tick, toggleGroupCmd(m.runtimeMode, row.group, entries)), true
			}
		}
		if sel := m.selected(); sel != nil {
			if sel.running {
				m.busy = fmt.Sprintf("Stopping '%s'...", sel.db.Name)
			} else {
				m.busy = fmt.Sprintf("Starting '%s'...", sel.db.Name)
			}
			return m, tea.Batch(m.spinner.Tick, toggleDBCmd(m.runtimeMode, *sel)), true
		}

	case "x":
		if m.focusPane != 0 {
			return m, nil, true
		}
		if sel := m.selected(); sel != nil {
			if !sel.running {
				return m, m.setToast(fmt.Sprintf("'%s' is stopped — press 's' to start it first", sel.db.Name), true), true
			}
			return m, tea.Exec(shellExecCmd{name: sel.db.Name, openShell: m.openShell}, func(err error) tea.Msg {
				return loadDatabasesCmd(m.runtimeMode)()
			}), true
		}

	case "b":
		if m.focusPane != 0 {
			return m, nil, true
		}
		if sel := m.selected(); sel != nil && m.busy == "" {
			if !sel.running {
				return m, m.setToast(fmt.Sprintf("'%s' is stopped — start it before backing up", sel.db.Name), true), true
			}
			m.backupInput = newBackupInput(sel.db.Name)
			m.modal = modalBackup
			return m, textinput.Blink, true
		}

	case "C":
		if m.focusPane != 0 {
			return m, nil, true
		}
		if sel := m.selected(); sel != nil && m.busy == "" {
			m.cloneState = newCloneModalState(sel.db.Name)
			m.modal = modalClone
			return m, textinput.Blink, true
		}

	case "L":
		if m.focusPane != 0 {
			return m, nil, true
		}
		if sel := m.selected(); sel != nil && m.busy == "" {
			if !sel.running {
				return m, m.setToast(fmt.Sprintf("'%s' is stopped — start it before restoring", sel.db.Name), true), true
			}
			m.restoreState = newRestoreModalState()
			m.modal = modalRestore
			if m.restoreState.customMode {
				m.restoreState.input.Focus()
				return m, textinput.Blink, true
			}
			return m, nil, true
		}

	case "d":
		if m.focusPane == 0 && m.selected() != nil && m.busy == "" {
			m.confirmMode = "remove"
			return m, nil, true
		}

	case "R":
		if m.focusPane == 0 && m.selected() != nil && m.busy == "" {
			m.confirmMode = "reset"
			return m, nil, true
		}
	}
	return m, nil, false
}

func (m dashboardModel) handlePaneTabKey(msg tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	switch msg.String() {
	case "1":
		m.focusPane = 0
		if m.activeTab == 2 && m.selectedTable == "" {
			m.renderTableOverviewToVP()
		}
		return m, nil, true

	case "2":
		m.focusPane = 1
		if m.activeTab == 2 && m.selectedTable == "" {
			m.renderTableOverviewToVP()
		}
		return m, nil, true

	case "tab":
		if m.focusPane == 1 {
			m.activeTab = (m.activeTab + 1) % tabCount
			if m.activeTab == 0 {
				m.refreshInfoViewport()
				return m, loadMetricsCmd(m.runtimeMode, m.selected()), true
			}
			return m, m.startLoadDetail(), true
		}

	case "shift+tab":
		if m.focusPane == 1 {
			m.activeTab = (m.activeTab + tabCount - 1) % tabCount
			if m.activeTab == 0 {
				m.refreshInfoViewport()
				return m, loadMetricsCmd(m.runtimeMode, m.selected()), true
			}
			return m, m.startLoadDetail(), true
		}

	case "p":
		if m.focusPane == 1 && m.activeTab == 0 {
			m.showPassword = !m.showPassword
			m.refreshInfoViewport()
			return m, nil, true
		}
	}
	return m, nil, false
}

func (m dashboardModel) handleFilterKey(msg tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	switch msg.String() {
	case "/":
		if m.focusPane == 1 {
			if m.activeTab == 1 {
				m.logSearching = true
				m.logSearchInput.Focus()
				return m, textinput.Blink, true
			}
			if m.activeTab == 2 && m.selectedTable == "" {
				if m.tableViewDiagram {
					m.tableViewDiagram = false
				}
				m.tableFiltering = true
				m.tableFilterInput.Focus()
				m.renderTableOverviewToVP()
				return m, textinput.Blink, true
			}
			return m, nil, true
		}
		m.filtering = true
		m.filterInput.Focus()
		return m, textinput.Blink, true

	case "esc":
		if m.focusPane == 1 && m.activeTab == 2 && m.selectedTable != "" {
			m.selectedTable = ""
			m.tableDetail = nil
			m.renderTableOverviewToVP()
			return m, nil, true
		}
		if m.focusPane == 1 && m.activeTab == 2 && m.selectedTable == "" && strings.TrimSpace(m.tableFilterInput.Value()) != "" {
			m.tableFilterInput.SetValue("")
			m.tableCursor = 0
			m.renderTableOverviewToVP()
			return m, nil, true
		}
		if m.focusPane == 1 && m.activeTab == 1 && m.logSearchQuery != "" {
			m.logSearchQuery = ""
			m.logSearchInput.SetValue("")
			m.refreshLogsViewport()
			return m, nil, true
		}
		if m.focusPane == 1 {
			m.focusPane = 0
			if m.activeTab == 2 && m.selectedTable == "" {
				m.renderTableOverviewToVP()
			}
			return m, nil, true
		}
		if strings.TrimSpace(m.filterInput.Value()) != "" {
			m.filterInput.SetValue("")
			m.applyFilter()
			return m, m.startLoadDetail(), true
		}
	}
	return m, nil, false
}

func (m dashboardModel) handleCursorKey(msg tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	switch msg.String() {
	case "up", "k":
		if m.focusPane == 0 {
			if m.cursor > 0 {
				m.cursor--
				m.ensureLeftVisible()
				m.resetRightSubstate()
				if m.activeTab == 0 {
					m.refreshInfoViewport()
					return m, loadMetricsCmd(m.runtimeMode, m.selected()), true
				}
				return m, m.startLoadDetail(), true
			}
		} else if m.gridViewActive() {
			return m.moveGridRow(-1)
		}
		model, cmd := m.scrollRight(-1)
		return model, cmd, true

	case "down", "j":
		if m.focusPane == 0 {
			if m.cursor < len(m.rows)-1 {
				m.cursor++
				m.ensureLeftVisible()
				m.resetRightSubstate()
				if m.activeTab == 0 {
					m.refreshInfoViewport()
					return m, loadMetricsCmd(m.runtimeMode, m.selected()), true
				}
				return m, m.startLoadDetail(), true
			}
		} else if m.gridViewActive() {
			return m.moveGridRow(1)
		}
		model, cmd := m.scrollRight(1)
		return model, cmd, true

	case "left", "h":
		if m.focusPane == 1 && m.gridViewActive() {
			m.moveGridColumn(-1)
			return m, nil, true
		}

	case "right", "l":
		if m.focusPane == 1 && m.gridViewActive() {
			m.moveGridColumn(1)
			return m, nil, true
		}

	case "pgup", "ctrl+u":
		model, cmd := m.scrollRight(-8)
		return model, cmd, true

	case "pgdown", "ctrl+d":
		model, cmd := m.scrollRight(8)
		return model, cmd, true
	}
	return m, nil, false
}

// gridViewActive reports whether the SQL data grid is the surface taking keys.
func (m dashboardModel) gridViewActive() bool {
	d := m.tableDetail
	return m.focusPane == 1 && m.activeTab == 2 && m.selectedTable != "" && m.tableDetailView == detailViewData &&
		d != nil && (d.kind == "" || d.kind == providers.EngineSQL)
}

func (m dashboardModel) moveGridRow(delta int) (tea.Model, tea.Cmd, bool) {
	d := m.tableDetail
	if len(d.rows) == 0 {
		return m, nil, true
	}
	body := max(1, m.tableDetailVP.Height-2)
	if next := m.explorerRowCursor + delta; next >= 0 && next < len(d.rows) {
		m.explorerRowCursor = next
		if next < m.gridVOffset {
			m.gridVOffset = next
		} else if next >= m.gridVOffset+body {
			m.gridVOffset = next - body + 1
		}
	}
	m.renderTableDetailToVP()
	return m, nil, true
}

func (m dashboardModel) pageGridCursor(delta int) (tea.Model, tea.Cmd) {
	d := m.tableDetail
	if d == nil || len(d.rows) == 0 {
		return m, nil
	}
	body := max(1, m.tableDetailVP.Height-2)
	step := body
	if delta < 0 {
		step = -body
	}
	m.explorerRowCursor = clampInt(m.explorerRowCursor+step, 0, len(d.rows)-1)
	if m.explorerRowCursor < m.gridVOffset {
		m.gridVOffset = m.explorerRowCursor
	} else if m.explorerRowCursor >= m.gridVOffset+body {
		m.gridVOffset = m.explorerRowCursor - body + 1
	}
	m.renderTableDetailToVP()
	return m, nil
}

func (m *dashboardModel) moveGridColumn(delta int) {
	d := m.tableDetail
	if d == nil {
		return
	}
	hidden := m.hiddenColumnMask(d)
	for j := m.explorerColCursor + delta; j >= 0 && j < len(d.cols); j += delta {
		if hidden == nil || !hidden[j] {
			m.explorerColCursor = j
			break
		}
	}
	m.ensureColumnVisible()
	m.renderTableDetailToVP()
}

// ensureColumnVisible scrolls the column window so the focused column is
// shown whole. A focused column that was just hidden moves to a shown one.
func (m *dashboardModel) ensureColumnVisible() {
	d := m.tableDetail
	if d == nil || len(d.cols) == 0 {
		return
	}
	hidden := m.hiddenColumnMask(d)
	if hidden != nil && hidden[m.explorerColCursor] {
		moved := false
		for j := m.explorerColCursor; j < len(d.cols) && !moved; j++ {
			if !hidden[j] {
				m.explorerColCursor, moved = j, true
			}
		}
		for j := m.explorerColCursor; j >= 0 && !moved; j-- {
			if !hidden[j] {
				m.explorerColCursor, moved = j, true
			}
		}
	}
	if hidden != nil && hidden[m.explorerColCursor] {
		return // nothing shown to move to
	}
	// Scroll the window until the focused column is shown whole. A column
	// before the window is behind the cursor's leftward moves and must pull
	// the window back; a column past it moves the window forward. When the
	// window already starts on the cursor, a column wider than the pane stays
	// there drawn narrow (computeGridLayout's first-column rule).
	widths := m.gridWidths(d)
	for first := m.gridFirstCol; ; {
		lay := computeGridLayout(widths, hidden, first, gridRowNumWidth(d), max(1, m.tableDetailVP.Width))
		if lay.whole(m.explorerColCursor, widths) || lay.first == m.explorerColCursor {
			m.gridFirstCol = lay.first
			return
		}
		if lay.first > m.explorerColCursor {
			first = m.explorerColCursor
			continue
		}
		first = lay.first + 1
	}
}

// clampGridCursor keeps the cursors inside the freshly loaded page.
func (m *dashboardModel) clampGridCursor() {
	d := m.tableDetail
	if d == nil || !m.gridViewActive() {
		return
	}
	m.explorerRowCursor = min(max(0, m.explorerRowCursor), max(0, len(d.rows)-1))
	body := max(0, m.tableDetailVP.Height-2)
	m.gridVOffset = clampInt(m.gridVOffset, 0, max(0, len(d.rows)-body))
	m.explorerColCursor = clampInt(m.explorerColCursor, 0, max(0, len(d.cols)-1))
	m.ensureColumnVisible()
}

// resetGridState clears everything that belongs to one open table. The page
// size and the hidden columns last for the session.
func (m *dashboardModel) resetGridState() {
	m.explorerOpts = tableExplorerOpts{PageSize: m.gridPageSize}
	m.explorerRowCursor = 0
	m.explorerColCursor = 0
	m.gridFirstCol = 0
	m.gridVOffset = 0
	m.tableDetailView = detailViewData
	m.gridLayout = gridLayout{}
	m.cellEdit = cellEditState{}
	m.tableDetailVP.GotoTop()
}

// openTable shows tableName in the detail pane and loads its first page.
func (m *dashboardModel) openTable(tableName, filter string) tea.Cmd {
	m.selectedTable = tableName
	m.tableDetail = nil
	m.resetGridState()
	m.explorerOpts.Filter = filter
	sel := m.selected()
	if sel == nil || !sel.running {
		return nil
	}
	m.busy = fmt.Sprintf("Inspecting '%s'...", tableName)
	return tea.Batch(m.spinner.Tick, loadTableDetailWithOptsCmd(sel.db, tableName, m.explorerOpts, m.tableSchema))
}

// reloadGrid loads the current page again, keeping the cursors where they are.
func (m dashboardModel) reloadGrid(reason string) (tea.Model, tea.Cmd, bool) {
	sel := m.selected()
	if sel == nil || !sel.running {
		return m, nil, true
	}
	m.busy = reason
	return m, tea.Batch(m.spinner.Tick,
		loadTableDetailWithOptsCmd(sel.db, m.selectedTable, m.explorerOpts, m.tableSchema)), true
}

// sortGridByColumn cycles the focused column: ascending, descending, off.
func (m dashboardModel) sortGridByColumn() (tea.Model, tea.Cmd, bool) {
	d := m.tableDetail
	if d == nil || len(d.cols) == 0 {
		return m, nil, true
	}
	name := d.cols[min(max(0, m.explorerColCursor), len(d.cols)-1)].name
	switch {
	case m.explorerOpts.SortCol != name:
		m.explorerOpts.SortCol, m.explorerOpts.SortDesc = name, false
	case !m.explorerOpts.SortDesc:
		m.explorerOpts.SortDesc = true
	default:
		m.explorerOpts.SortCol, m.explorerOpts.SortDesc = "", false
	}
	m.explorerOpts.Page = 0
	m.explorerRowCursor = 0
	m.gridVOffset = 0
	return m.reloadGrid(fmt.Sprintf("Sorting '%s'...", m.selectedTable))
}

func (m dashboardModel) cycleGridPageSize(delta int) (tea.Model, tea.Cmd, bool) {
	sizes := []int{50, 100, 200}
	idx := slices.Index(sizes, m.gridPageSize)
	if idx < 0 {
		idx = 0
	}
	size := sizes[clampInt(idx+delta, 0, len(sizes)-1)]
	if size == m.gridPageSize {
		return m, nil, true
	}
	m.gridPageSize = size
	m.explorerOpts.PageSize = size
	m.explorerOpts.Page = 0
	m.explorerRowCursor = 0
	m.gridVOffset = 0
	return m.reloadGrid(fmt.Sprintf("Loading %d rows per page...", size))
}

func (m dashboardModel) openCopyMenu() (tea.Model, tea.Cmd, bool) {
	d := m.tableDetail
	sel := m.selected()
	if d == nil || sel == nil || len(d.rows) == 0 || len(d.cols) == 0 {
		return m, nil, true
	}
	m.copyMenuState = newCopyMenuState(d, sel.db.Provider,
		min(max(0, m.explorerRowCursor), len(d.rows)-1), min(max(0, m.explorerColCursor), len(d.cols)-1))
	m.modal = modalCopyMenu
	return m, nil, true
}

func (m dashboardModel) openGridExport() (tea.Model, tea.Cmd, bool) {
	sel := m.selected()
	if sel == nil || !sel.running || m.busy != "" {
		return m, m.setToast("Database must be running to export rows", true), true
	}
	m.exportState = newExportModalState(sel.db.Name, m.selectedTable)
	m.modal = modalExport
	return m, textinput.Blink, true
}

// jumpToForeignKey opens the table a foreign key points at, filtered to the
// referenced row.
func (m dashboardModel) jumpToForeignKey() (tea.Model, tea.Cmd, bool) {
	d := m.tableDetail
	if d == nil || len(d.rows) == 0 || len(d.cols) == 0 {
		return m, nil, true
	}
	rowIdx := min(max(0, m.explorerRowCursor), len(d.rows)-1)
	colIdx := min(max(0, m.explorerColCursor), len(d.cols)-1)
	col := d.cols[colIdx]
	var target *tableRelation
	if m.tableSchema != nil {
		for i := range m.tableSchema.relations {
			rel := &m.tableSchema.relations[i]
			if rel.fromTable == d.tableName && rel.fromCol == col.name {
				target = rel
				break
			}
		}
	}
	if target == nil {
		return m, m.setToast(fmt.Sprintf("%s is not a foreign key", col.name), true), true
	}
	if d.rows[rowIdx][colIdx] == nil {
		return m, m.setToast(fmt.Sprintf("%s is NULL: nothing to open", col.name), true), true
	}
	sel := m.selected()
	if sel == nil || !sel.running || m.busy != "" {
		return m, nil, true
	}
	if !slices.Contains(m.detailTables, target.toTable) {
		return m, m.setToast(fmt.Sprintf("Referenced table %s is not in this database", target.toTable), true), true
	}
	literal, ok := gridDialectFor(sel.db.Provider).literal(d.rows[rowIdx][colIdx])
	if !ok {
		return m, m.setToast("Cannot build a filter for this value type", true), true
	}
	dialect := gridDialectFor(sel.db.Provider)
	filter := dialect.ident(target.toCol) + " = " + literal
	return m, (&m).openTable(target.toTable, filter), true
}

func (m dashboardModel) handleExplorerKey(msg tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	onTablesTab := m.focusPane == 1 && m.activeTab == 2
	inGrid := onTablesTab && m.gridViewActive()
	switch msg.String() {
	case "W":
		if onTablesTab && m.selectedTable != "" {
			m.explorerFiltering = true
			m.explorerFilterInput.SetValue(m.explorerOpts.Filter)
			m.explorerFilterInput.Focus()
			return m, textinput.Blink, true
		}

	case "o":
		if inGrid {
			return m.sortGridByColumn()
		}

	case ",":
		if onTablesTab && m.selectedTable != "" && m.explorerOpts.Page > 0 {
			m.explorerOpts.Page--
			m.explorerRowCursor = 0
			m.gridVOffset = 0
			return m.reloadGrid(fmt.Sprintf("Loading page %d...", m.explorerOpts.Page+1))
		}

	case ".":
		if onTablesTab && m.selectedTable != "" && m.tableDetail != nil {
			pageSize := max(1, m.tableDetail.pageSize)
			totalPages := max(1, int((m.tableDetail.totalRows+int64(pageSize)-1)/int64(pageSize)))
			if m.explorerOpts.Page+1 < totalPages {
				m.explorerOpts.Page++
				m.explorerRowCursor = 0
				m.gridVOffset = 0
				return m.reloadGrid(fmt.Sprintf("Loading page %d...", m.explorerOpts.Page+1))
			}
			return m, nil, true
		}

	case "-", "+", "=":
		if inGrid {
			delta := 1
			if msg.String() == "-" {
				delta = -1
			}
			return m.cycleGridPageSize(delta)
		}

	case "0":
		if inGrid {
			m.explorerColCursor = 0
			m.gridFirstCol = 0
			m.ensureColumnVisible() // column 0 may be hidden
			m.renderTableDetailToVP()
			return m, nil, true
		}

	case "f":
		if onTablesTab && m.selectedEngineKind() == providers.EngineSQL {
			if m.selectedTable != "" {
				if m.tableDetailView == detailViewData {
					return m.openColumnPicker()
				}
				return m, nil, true
			}
			m.tableShowFields = !m.tableShowFields
			m.renderTableOverviewToVP()
			stateLabel := "hidden"
			if m.tableShowFields {
				stateLabel = "shown"
			}
			return m, m.setToast("Table fields: "+stateLabel, false), true
		}

	case "v":
		if onTablesTab && m.selectedEngineKind() == providers.EngineSQL {
			// one table open: Data, Structure, Diagram
			if d := m.tableDetail; m.selectedTable != "" && d != nil && (d.kind == "" || d.kind == providers.EngineSQL) {
				m.tableDetailView = (m.tableDetailView + 1) % 3
				m.renderTableDetailToVP()
				return m, nil, true
			}
			m.tableViewDiagram = !m.tableViewDiagram
			if m.selectedTable != "" {
				m.renderTableDetailToVP()
			} else {
				m.renderTableOverviewToVP()
			}
			modeLabel := "list/table"
			if m.tableViewDiagram {
				modeLabel = "diagram"
			}
			return m, m.setToast("Tables view: "+modeLabel, false), true
		}

	case "e":
		if inGrid {
			return m.openRowEditor(rowEdit, false)
		}

	case "i":
		if inGrid {
			return m.startCellEdit()
		}

	case "n":
		if inGrid {
			return m.openRowEditor(rowInsert, false)
		}

	case "p":
		if inGrid {
			return m.openRowEditor(rowInsert, true)
		}

	case "d":
		if inGrid {
			return m.askDeleteRow()
		}

	case "c":
		if inGrid {
			return m.openCopyMenu()
		}

	case "g":
		if inGrid {
			return m.jumpToForeignKey()
		}

	case "E":
		if inGrid {
			return m.openGridExport()
		}
	}
	return m, nil, false
}

// erdOverviewActive reports whether the ERD overview is the surface taking
// input. tableViewDiagram is true by default even for KV/document engines,
// which have no ERD, so the engine must be checked too.
func (m dashboardModel) erdOverviewActive() bool {
	return m.activeTab == 2 && m.selectedTable == "" && m.tableViewDiagram &&
		m.selectedEngineKind() == providers.EngineSQL
}

func (m dashboardModel) handleERDKey(msg tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	inDiagramOverview := m.erdOverviewActive() && m.focusPane == 1

	// Spatial cursor movement over the drawn grid: plain arrows walk cards
	// (up/down rows, left/right columns), Shift+Arrows pan the canvas.
	// Navigation re-centers the view on the selection; panning is free and
	// silences auto-follow until the cursor moves again.
	if inDiagramOverview {
		move := func(dCol, dRow int) {
			if !m.erdMoveCursor(dCol, dRow) {
				return
			}
			m.erdFollow = true
			m.renderTableOverviewToVP()
			m.followERDCursor()
		}
		switch msg.String() {
		case "up", "k":
			move(0, -1)
			return m, nil, true
		case "down", "j":
			move(0, 1)
			return m, nil, true
		case "left":
			move(-1, 0)
			return m, nil, true
		case "right":
			move(1, 0)
			return m, nil, true
		case "pgup", "ctrl+u":
			move(0, -2)
			return m, nil, true
		case "pgdown", "ctrl+d":
			move(0, 2)
			return m, nil, true
		}
	}

	switch msg.String() {
	case "shift+left", "<":
		if inDiagramOverview && msg.String() == "shift+left" {
			m.erdFollow = false
			m.panERD(-8, 0)
			return m, nil, true
		}
		if m.focusPane == 1 && m.activeTab == 3 && m.queryResult != nil && m.queryResult.isSelect {
			m.queryXOffset = max(0, m.queryXOffset-8)
			m.renderQueryResultToVP()
			return m, nil, true
		}

	case "shift+right", ">":
		if inDiagramOverview && msg.String() == "shift+right" {
			m.erdFollow = false
			m.panERD(8, 0)
			return m, nil, true
		}
		if m.focusPane == 1 && m.activeTab == 3 && m.queryResult != nil && m.queryResult.isSelect {
			w := max(24, m.queryVP.Width)
			maxX := max(0, m.queryTotalW-w)
			m.queryXOffset = min(maxX, m.queryXOffset+8)
			m.renderQueryResultToVP()
			return m, nil, true
		}

	case "shift+up":
		if inDiagramOverview {
			m.erdFollow = false
			m.panERD(0, -3)
			return m, nil, true
		}

	case "shift+down":
		if inDiagramOverview {
			m.erdFollow = false
			m.panERD(0, 3)
			return m, nil, true
		}

	case "+", "=":
		if inDiagramOverview {
			if m.erdZoom < 2 {
				m.erdZoom++
				m.renderTableOverviewToVP()
				if m.erdFollow {
					m.followERDCursor()
				}
			}
			return m, nil, true
		}

	case "-":
		if inDiagramOverview {
			if m.erdZoom > 0 {
				m.erdZoom--
				m.renderTableOverviewToVP()
				if m.erdFollow {
					m.followERDCursor()
				}
			}
			return m, nil, true
		}

	case "0":
		if inDiagramOverview {
			m.erdZoom = 1
			m.erdXOffset = 0
			m.erdYOffset = 0
			m.erdFollow = true
			m.renderTableOverviewToVP()
			return m, nil, true
		}
		if m.focusPane == 1 && m.activeTab == 3 && m.queryResult != nil && m.queryResult.isSelect {
			m.queryXOffset = 0
			m.renderQueryResultToVP()
			return m, nil, true
		}
	}
	return m, nil, false
}

func (m dashboardModel) handleQueryKey(msg tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	switch msg.String() {
	case "E":
		if m.focusPane == 1 && m.activeTab == 3 && m.busy == "" {
			sel := m.selected()
			if sel == nil || !sel.running {
				return m, m.setToast("Database must be running to run EXPLAIN", true), true
			}
			eq, err := buildExplainQuery(sel.db.Provider, m.queryInput.Value())
			if err != nil {
				return m, m.setToast(err.Error(), true), true
			}
			m.busy = "Running EXPLAIN..."
			return m, tea.Batch(m.spinner.Tick, runQuickSQLCmd(m.runtimeMode, sel.db, eq)), true
		}
		if (m.focusPane == 0 || m.activeTab == 0) && m.busy == "" {
			if sel := m.selected(); sel != nil {
				m.editDBState = newEditDBModalState(sel.db, m.knownGroupNames())
				m.modal = modalEditDB
				return m, textinput.Blink, true
			}
		}

	case "ctrl+s":
		if m.focusPane == 1 && m.activeTab == 3 {
			if strings.TrimSpace(m.queryInput.Value()) == "" {
				return m, m.setToast("Write a query before saving", true), true
			}
			m.saveQueryState = newSaveQueryModalState()
			m.modal = modalSaveQuery
			return m, textinput.Blink, true
		}

	case "ctrl+o", "O":
		if m.focusPane == 1 && m.activeTab == 3 {
			provName := ""
			if sel := m.selected(); sel != nil {
				provName = sel.db.Provider
			}
			m.snippetsState = snippetsModalState{
				items: filterSavedQueries(m.savedQueries, provName, ""),
			}
			m.modal = modalSnippets
			return m, nil, true
		}

	case "e":
		if m.focusPane == 1 && m.activeTab == 3 && m.busy == "" {
			sel := m.selected()
			if sel == nil || m.queryResult == nil || !m.queryResult.isSelect {
				return m, m.setToast("Run a SELECT query before exporting", true), true
			}
			m.exportState = newExportModalState(sel.db.Name, "")
			m.modal = modalExport
			return m, textinput.Blink, true
		}

	case "i":
		if m.focusPane == 1 && m.activeTab == 3 {
			m.queryInput.Focus()
			return m, textinput.Blink, true
		}

	case "Q":
		if m.focusPane == 1 && m.activeTab == 2 {
			sel := m.selected()
			if sel == nil || !sel.running {
				return m, m.setToast("Database must be running to query table", true), true
			}
			tName := m.selectedTable
			if tName == "" {
				vis := m.visibleTables()
				if len(vis) > 0 && m.tableCursor < len(vis) {
					tName = vis[m.tableCursor]
				}
			}
			if tName == "" {
				return m, nil, true
			}
			q := buildTableSelectQuery(sel.db.Provider, tName)
			m.activeTab = 3
			m.queryInput.SetValue(q)
			m.queryInput.Blur()
			m.queryHistory = recordQueryHistory(m.queryHistory, q)
			_ = saveQueryHistory(m.queryHistory)
			m.queryHistIdx = -1
			m.queryDraft = ""
			m.queryLoading = true
			m.busy = "Running query..."
			return m, tea.Batch(m.spinner.Tick, runQuickSQLCmd(m.runtimeMode, sel.db, q)), true
		}
	}
	return m, nil, false
}

func (m dashboardModel) handleCopyKey(msg tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	if msg.String() != "c" {
		return m, nil, false
	}
	if m.focusPane != 1 {
		return m, nil, true
	}
	switch m.activeTab {
	case 0:
		if sel := m.selected(); sel != nil && sel.connStr != "" {
			if err := clipboard.WriteAll(sel.connStr); err != nil {
				return m, m.setToast(fmt.Sprintf("Clipboard error: %v", err), true), true
			}
			return m, m.setToast(fmt.Sprintf("Copied connection string for '%s'", sel.db.Name), false), true
		}
	case 3:
		if m.queryResult == nil {
			return m, m.setToast("Run a query before copying", true), true
		}
		if m.queryResult.rawOutput != "" {
			if err := clipboard.WriteAll(m.queryResult.rawOutput); err != nil {
				return m, m.setToast(fmt.Sprintf("Clipboard error: %v", err), true), true
			}
			return m, m.setToast("Copied command output to clipboard", false), true
		}
		if !m.queryResult.isSelect {
			return m, m.setToast("Run a SELECT query before copying", true), true
		}
		data, err := formatQueryResultJSON(m.queryResult)
		if err != nil {
			return m, m.setToast(err.Error(), true), true
		}
		if err := clipboard.WriteAll(string(data)); err != nil {
			return m, m.setToast(fmt.Sprintf("Clipboard error: %v", err), true), true
		}
		return m, m.setToast(fmt.Sprintf("Copied %d row(s) as JSON", len(m.queryResult.rows)), false), true
	}
	return m, nil, false
}

func (m dashboardModel) handleLogsKey(msg tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	switch msg.String() {
	case "N":
		if m.focusPane == 1 && m.activeTab == 1 && len(m.logMatchLines) > 0 {
			m.logMatchCurrent = (m.logMatchCurrent + len(m.logMatchLines) - 1) % len(m.logMatchLines)
			m.logsVP.SetYOffset(max(0, m.logMatchLines[m.logMatchCurrent]-2))
			return m, nil, true
		}

	case "f":
		if m.focusPane == 1 && m.activeTab == 1 {
			m.logFollow = !m.logFollow
			if m.logFollow {
				m.logsVP.GotoBottom()
			}
			stateLabel := "off"
			if m.logFollow {
				stateLabel = "on"
			}
			return m, m.setToast("Log auto-follow: "+stateLabel, false), true
		}
	}
	return m, nil, false
}

func (m dashboardModel) handleEnterKey(msg tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	switch msg.String() {
	case "enter", " ":
		if m.focusPane == 0 {
			if row := m.selectedRow(); row != nil && row.isGroup {
				m.collapsedGroups[row.group] = !m.collapsedGroups[row.group]
				m.rebuildRows()
				return m, nil, true
			}
			if m.selected() != nil && msg.String() == "enter" {
				m.focusPane = 1
				if m.activeTab == 2 && m.selectedTable == "" {
					m.renderTableOverviewToVP()
				}
				return m, nil, true
			}
		} else if m.activeTab == 2 {
			if m.gridViewActive() && msg.String() == "enter" && len(m.tableDetail.rows) > 0 {
				return m.openRowEditor(rowView, false)
			}
			vis := m.visibleTables()
			if m.selectedTable == "" && len(vis) > 0 && m.tableCursor < len(vis) {
				sel := m.selected()
				if sel != nil && sel.running {
					return m, (&m).openTable(vis[m.tableCursor], ""), true
				}
			}
		} else if m.activeTab == 3 && msg.String() == "enter" {
			m.queryInput.Focus()
			return m, textinput.Blink, true
		}
	}
	return m, nil, false
}

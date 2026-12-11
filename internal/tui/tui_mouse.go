package tui

import (
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

func (m dashboardModel) erdCanvasOrigin() (int, int) {
	stacked, leftW, leftH, _, _ := m.layoutDimensions()
	originX := leftW + 4
	originY := 5
	if stacked {
		originX = 2
		originY = leftH + 6
	}
	return originX, originY
}
func (m dashboardModel) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	if m.modal != modalNone {
		return m, nil
	}
	stacked, leftW, leftH, _, _ := m.layoutDimensions()

	if m.erdDragging {
		if msg.Action == tea.MouseActionMotion {
			dx := m.erdDragLastX - msg.X
			dy := m.erdDragLastY - msg.Y
			if dx != 0 || dy != 0 {
				m.erdDragMoved = true
				m.erdFollow = false
				m.panERD(dx, dy)
				m.erdDragLastX = msg.X
				m.erdDragLastY = msg.Y
			}
			return m, nil
		}
		if msg.Action == tea.MouseActionRelease {
			wasMoved := m.erdDragMoved
			m.erdDragging = false
			m.erdDragMoved = false
			if !wasMoved && m.activeTab == 2 && m.selectedTable == "" && m.tableViewDiagram {
				originX, originY := m.erdCanvasOrigin()
				cx := msg.X - originX + m.erdXOffset
				cy := msg.Y - originY + m.erdYOffset
				if hit := erdHitTest(m.erdLayout, cx, cy); hit != "" {
					for i, t := range m.detailTables {
						if t == hit {
							m.tableCursor = i
							break
						}
					}
					if m.lastERDClickTable == hit && time.Since(m.lastERDClickAt) < 450*time.Millisecond {
						m.lastERDClickTable = ""
						sel := m.selected()
						if sel != nil && sel.running {
							return m, (&m).openTable(hit, "")
						}
					}
					m.lastERDClickTable = hit
					m.lastERDClickAt = time.Now()
					// Selecting a card is cursor navigation: re-enable follow
					// and center the view on the clicked table.
					m.erdFollow = true
					m.renderTableOverviewToVP()
					m.followERDCursor()
				}
			}
			return m, nil
		}
	}

	switch msg.Button {
	case tea.MouseButtonWheelUp:
		if (!stacked && msg.X < leftW+2) || (stacked && msg.Y < leftH+2) {
			if m.cursor > 0 {
				m.cursor--
				m.ensureLeftVisible()
				m.resetRightSubstate()
				return m, m.startLoadDetail()
			}
			return m, nil
		}
		if m.activeTab == 2 && m.selectedTable == "" && m.tableViewDiagram {
			m.erdFollow = false
			m.panERD(0, -3)
			return m, nil
		}
		if m.gridViewActive() {
			return m.scrollGridRows(-3)
		}
		return m.scrollRight(-3)

	case tea.MouseButtonWheelDown:
		if (!stacked && msg.X < leftW+2) || (stacked && msg.Y < leftH+2) {
			if m.cursor < len(m.rows)-1 {
				m.cursor++
				m.ensureLeftVisible()
				m.resetRightSubstate()
				return m, m.startLoadDetail()
			}
			return m, nil
		}
		if m.activeTab == 2 && m.selectedTable == "" && m.tableViewDiagram {
			m.erdFollow = false
			m.panERD(0, 3)
			return m, nil
		}
		if m.gridViewActive() {
			return m.scrollGridRows(3)
		}
		return m.scrollRight(3)

	case tea.MouseButtonLeft:
		if msg.Action != tea.MouseActionPress {
			return m, nil
		}
		// Click in left pane
		inLeft := (!stacked && msg.X < leftW+2) || (stacked && msg.Y >= 1 && msg.Y < leftH+2)
		if inLeft {
			m.focusPane = 0
			headerLines := 3 // top header + "Databases" + blank
			if m.filtering || strings.TrimSpace(m.filterInput.Value()) != "" {
				headerLines++
			}
			idx := m.leftOffset + (msg.Y - headerLines)
			if idx >= 0 && idx < len(m.rows) {
				if idx == m.cursor && m.rows[idx].isGroup {
					m.collapsedGroups[m.rows[idx].group] = !m.collapsedGroups[m.rows[idx].group]
					m.rebuildRows()
					return m, nil
				}
				m.cursor = idx
				m.ensureLeftVisible()
				m.resetRightSubstate()
				return m, m.startLoadDetail()
			}
			return m, nil
		}
		// Click in right pane
		rightWasFocused := m.focusPane == 1
		m.focusPane = 1
		tabY := 2
		if stacked {
			tabY = leftH + 3
		}
		if msg.Y == tabY {
			relX := msg.X
			if !stacked {
				relX -= leftW + 4
			}
			// Tabs map from the left edge; the pane-number keycap sits past
			// the last tab at the right edge, so clicks there match nothing.
			if relX >= 0 {
				tabs := m.tabLabels()
				posX := 0
				for i, label := range tabs {
					w := lipgloss.Width(label) + 2 // Padding(0, 1)
					if relX >= posX && relX < posX+w {
						m.activeTab = i
						if m.activeTab == 0 {
							m.refreshInfoViewport()
							return m, loadMetricsCmd(m.runtimeMode, m.selected())
						}
						return m, m.startLoadDetail()
					}
					posX += w + 1 // " " separator
				}
			}
			return m, nil
		}
		if m.gridViewActive() {
			return m.clickGrid(msg.X, msg.Y, stacked, leftW, leftH, rightWasFocused)
		}
		if m.activeTab == 2 && m.selectedTable == "" && m.tableViewDiagram {
			_, originY := m.erdCanvasOrigin()
			if msg.Y >= originY {
				m.erdDragging = true
				m.erdDragLastX = msg.X
				m.erdDragLastY = msg.Y
				m.erdDragMoved = false
			}
		}
	}
	return m, nil
}
func (m *dashboardModel) panERD(dx, dy int) {
	if m.erdLayout == nil || m.erdLayout.canvas == nil {
		return
	}
	w, h := m.erdViewSize()
	maxX := max(0, m.erdLayout.canvas.w-w)
	maxY := max(0, m.erdLayout.canvas.h-h)
	m.erdXOffset = max(0, min(maxX, m.erdXOffset+dx))
	m.erdYOffset = max(0, min(maxY, m.erdYOffset+dy))
}

// erdViewSize returns the visible window size of the ERD canvas — the same
// dimensions renderTablesTab draws with, so pan bounds and rendering can
// never disagree.
func (m dashboardModel) erdViewSize() (int, int) {
	w := max(24, m.tableOverviewVP.Width)
	h := max(4, m.tableOverviewVP.Height)
	selTbl := ""
	if m.tableCursor >= 0 && m.tableCursor < len(m.detailTables) {
		selTbl = m.detailTables[m.tableCursor]
	}
	if fkLine := formatTableRelationsSummary(selTbl, m.tableSchema, w); fkLine != "" && h > 5 {
		h--
	}
	return w, h
}

// gridOrigin is the terminal cell where the grid's header line starts.
func (m dashboardModel) gridOrigin(stacked bool, leftW, leftH int) (x, y int) {
	x, y = leftW+4, 6
	if stacked {
		x, y = 2, leftH+6
	}
	if m.explorerFiltering {
		y++
	}
	return x, y
}

// gridColumnAt maps a column of the grid to the data column drawn there.
func (m dashboardModel) gridColumnAt(x int) int {
	lay := m.gridLayout
	for k, cx := range lay.colX {
		if x >= cx && x < cx+lay.colW[k] {
			return lay.colIdx[k]
		}
	}
	return -1
}

func (m dashboardModel) scrollGridRows(delta int) (tea.Model, tea.Cmd) {
	d := m.tableDetail
	if d == nil {
		return m, nil
	}
	body := max(1, m.tableDetailVP.Height-2)
	m.gridVOffset = clampInt(m.gridVOffset+delta, 0, max(0, len(d.rows)-body))
	(&m).renderTableDetailToVP()
	return m, nil
}

// clickGrid handles a click on the data grid: the header sorts that column,
// a row selects it at the clicked column. The first click on an unfocused
// pane only moves the focus there.
func (m dashboardModel) clickGrid(x, y int, stacked bool, leftW, leftH int, wasFocused bool) (tea.Model, tea.Cmd) {
	d := m.tableDetail
	if d == nil {
		return m, nil
	}
	originX, headerY := m.gridOrigin(stacked, leftW, leftH)
	if y < headerY {
		return m, nil
	}
	colIdx := m.gridColumnAt(x - originX)

	if y == headerY {
		if !wasFocused || colIdx < 0 {
			return m, nil
		}
		m.explorerColCursor = colIdx
		next, cmd, _ := m.sortGridByColumn()
		return next, cmd
	}
	if y == headerY+1 {
		return m, nil
	}
	rowIdx := m.gridVOffset + (y - headerY - 2)
	if rowIdx < 0 || rowIdx >= len(d.rows) {
		return m, nil
	}
	m.explorerRowCursor = rowIdx
	if colIdx >= 0 {
		m.explorerColCursor = colIdx
	}
	(&m).ensureColumnVisible()
	(&m).renderTableDetailToVP()
	return m, nil
}

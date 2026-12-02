package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/iqbalmu/xmdb/internal/progress"
	"github.com/iqbalmu/xmdb/internal/providers"
	"github.com/iqbalmu/xmdb/internal/service"
)

func styleLogLine(line string) string {
	upper := strings.ToUpper(line)
	switch {
	case strings.Contains(upper, "FATAL") || strings.Contains(upper, "PANIC") || strings.Contains(upper, "ERROR"):
		return styleLogError.Render(line)
	case strings.Contains(upper, "WARN"):
		return styleLogWarn.Render(line)
	default:
		return line
	}
}

func (m *dashboardModel) renderTableOverviewToVP() {
	kind := m.selectedEngineKind()
	if len(m.detailTables) == 0 {
		m.erdLayout = nil
		if sel := m.selected(); sel != nil && !sel.running {
			m.tableOverviewVP.SetContent(styleMutedText.Render("Database is stopped. Press 's' in Sidebar to start it."))
			return
		}
		switch kind {
		case providers.EngineKV:
			m.tableOverviewVP.SetContent(styleMutedText.Render("(no keys found)"))
		case providers.EngineDocument:
			m.tableOverviewVP.SetContent(styleMutedText.Render("(no collections found)"))
		default:
			m.tableOverviewVP.SetContent(styleMutedText.Render("(no tables found)"))
		}
		return
	}
	w := max(24, m.tableOverviewVP.Width)
	focused := m.focusPane == 1

	if kind == providers.EngineKV {
		m.erdLayout = nil
		vis := m.visibleTables()
		if len(vis) == 0 {
			m.tableOverviewVP.SetContent(styleMutedText.Render("(no matching keys)"))
			return
		}
		infoByKey := make(map[string]providers.KVKeyInfo, len(m.kvKeys))
		for _, k := range m.kvKeys {
			infoByKey[k.Key] = k
		}
		var lines []string
		for i, keyName := range vis {
			meta := infoByKey[keyName]
			ttl := "∞"
			if meta.TTL >= 0 {
				ttl = fmt.Sprintf("%ds", meta.TTL)
			}
			row := fmt.Sprintf("  %-28s  %-8s  ttl:%s", keyName, meta.Type, ttl)
			if lipgloss.Width(row) > w {
				row = ansi.Truncate(row, w-1, "…")
			}
			if i == m.tableCursor && focused {
				row = styleSelectedRow.Width(w).Render("▸ " + strings.TrimPrefix(row, "  "))
			}
			lines = append(lines, row)
		}
		m.tableOverviewVP.SetContent(strings.Join(lines, "\n"))
		return
	}

	if kind == providers.EngineDocument {
		m.erdLayout = nil
		vis := m.visibleTables()
		if len(vis) == 0 {
			m.tableOverviewVP.SetContent(styleMutedText.Render("(no matching collections)"))
			return
		}
		countByCol := make(map[string]int64, len(m.docCollections))
		for _, c := range m.docCollections {
			countByCol[c.Name] = c.Count
		}
		var lines []string
		for i, colName := range vis {
			row := fmt.Sprintf("  %-32s  (%d docs)", colName, countByCol[colName])
			if lipgloss.Width(row) > w {
				row = ansi.Truncate(row, w-1, "…")
			}
			if i == m.tableCursor && focused {
				row = styleSelectedRow.Width(w).Render("▸ " + strings.TrimPrefix(row, "  "))
			}
			lines = append(lines, row)
		}
		m.tableOverviewVP.SetContent(strings.Join(lines, "\n"))
		return
	}

	if m.tableViewDiagram {
		m.erdLayout = buildTableOverviewERDWithZoom(m.detailTables, m.tableSchema, m.tableCursor, focused, m.tableShowFields, m.erdZoom)
		if m.erdLayout != nil && m.erdLayout.canvas != nil {
			// Clamp to canvas bounds only — never snap back to the selected
			// table here. This render also runs after every periodic refresh,
			// so auto-following the cursor would yank the viewport away from
			// wherever the user panned; following is explicit (followERDCursor).
			m.panERD(0, 0)
		}
		return
	}

	m.erdLayout = nil
	vis := m.visibleTables()
	if len(vis) == 0 {
		m.tableOverviewVP.SetContent(styleMutedText.Render("(no matching tables)"))
		return
	}
	content, cursorLine := formatTableOverviewList(vis, m.tableSchema, m.tableCursor, focused, m.tableShowFields, w)
	m.tableOverviewVP.SetContent(content)
	if m.tableOverviewVP.Height > 0 {
		if cursorLine < m.tableOverviewVP.YOffset {
			m.tableOverviewVP.SetYOffset(cursorLine)
		} else if cursorLine >= m.tableOverviewVP.YOffset+m.tableOverviewVP.Height {
			m.tableOverviewVP.SetYOffset(max(0, cursorLine-m.tableOverviewVP.Height+3))
		}
	}
}

func (m *dashboardModel) renderTableDetailToVP() {
	if m.tableDetail == nil {
		return
	}
	if m.tableDetail.kind != "" && m.tableDetail.kind != providers.EngineSQL {
		title := "Key: " + m.tableDetail.tableName
		if m.tableDetail.kind == providers.EngineDocument {
			pageSize := max(1, m.tableDetail.pageSize)
			totalPages := max(1, int((m.tableDetail.totalRows+int64(pageSize)-1)/int64(pageSize)))
			title = fmt.Sprintf("Collection: %s  •  Page %d/%d (%d docs)", m.tableDetail.tableName, m.tableDetail.page+1, totalPages, m.tableDetail.totalRows)
			if m.tableDetail.filter != "" {
				title += "  •  filter: " + m.tableDetail.filter
			}
		}
		content := styleSectionTitle.Render(title) + "\n\n" + m.tableDetail.rawText
		m.tableDetailVP.SetContent(content)
		m.tableDetailVP.GotoTop()
		return
	}
	w := max(24, m.tableDetailVP.Width)
	var b strings.Builder

	if m.tableViewDiagram {
		b.WriteString(formatTableDetailDiagram(m.tableDetail, m.tableSchema, m.tableShowFields, w))
	} else {
		b.WriteString(styleSectionTitle.Render("Schema: "+m.tableDetail.tableName) + "\n")
		if m.tableShowFields {
			b.WriteString(formatCompactTable(m.tableDetail.schemaCols, m.tableDetail.schemaRows, w))
		} else {
			b.WriteString(styleMutedText.Render(fmt.Sprintf("(%d fields hidden — press 'f' to show)", len(m.tableDetail.schemaRows))) + "\n")
		}
	}

	pageSize := max(1, m.tableDetail.pageSize)
	totalPages := max(1, int((m.tableDetail.totalRows+int64(pageSize)-1)/int64(pageSize)))
	previewTitle := fmt.Sprintf("Rows — Page %d/%d (%d total)", m.tableDetail.page+1, totalPages, m.tableDetail.totalRows)
	if m.tableDetail.sortCol != "" {
		dir := "ASC"
		if m.tableDetail.sortDesc {
			dir = "DESC"
		}
		previewTitle += fmt.Sprintf("  •  ORDER BY %s %s", m.tableDetail.sortCol, dir)
	}
	if m.tableDetail.filter != "" {
		previewTitle += fmt.Sprintf("  •  WHERE %s", m.tableDetail.filter)
	}
	b.WriteString("\n" + styleSectionTitle.Render(previewTitle) + "\n")
	if len(m.tableDetail.previewCols) == 0 || len(m.tableDetail.previewRows) == 0 {
		b.WriteString(styleMutedText.Render("(no matching rows)") + "\n")
	} else {
		dispCols := append([]string{"#"}, m.tableDetail.previewCols...)
		dispRows := make([][]string, len(m.tableDetail.previewRows))
		startRow := m.tableDetail.page*pageSize + 1
		for i, r := range m.tableDetail.previewRows {
			marker := fmt.Sprintf("%d", startRow+i)
			if i == m.explorerRowCursor {
				marker = "▸" + marker
			}
			rowCopy := make([]string, 0, len(r)+1)
			rowCopy = append(rowCopy, marker)
			rowCopy = append(rowCopy, r...)
			dispRows[i] = rowCopy
		}
		tableStr := formatCompactTable(dispCols, dispRows, w)
		// Highlight the currently selected data row across the full width.
		tLines := strings.Split(strings.TrimRight(tableStr, "\n"), "\n")
		selectedIdx := 2 + m.explorerRowCursor // header + separator + row
		if selectedIdx >= 2 && selectedIdx < len(tLines) {
			plain := ansi.Strip(tLines[selectedIdx])
			tLines[selectedIdx] = styleSelectedRow.Width(w).Render(plain)
		}
		b.WriteString(strings.Join(tLines, "\n") + "\n")
	}
	m.tableDetailVP.SetContent(b.String())
	m.tableDetailVP.GotoTop()
	m.explorerCursorLine = -1
	if n := len(m.tableDetail.previewRows); n > 0 {
		m.explorerCursorLine = strings.Count(b.String(), "\n") - n + m.explorerRowCursor
	}
}

// followExplorerCursor scrolls the detail viewport so the selected preview row stays visible.
func (m *dashboardModel) followExplorerCursor() {
	if m.explorerCursorLine < 0 || m.tableDetailVP.Height <= 0 {
		return
	}
	if m.explorerCursorLine < m.tableDetailVP.YOffset {
		m.tableDetailVP.SetYOffset(m.explorerCursorLine)
	} else if m.explorerCursorLine >= m.tableDetailVP.YOffset+m.tableDetailVP.Height {
		m.tableDetailVP.SetYOffset(max(0, m.explorerCursorLine-m.tableDetailVP.Height+1))
	}
}

func (m *dashboardModel) renderQueryResultToVP() {
	if m.queryErr != nil {
		m.queryVP.SetContent(styleErrorText.Render("Error:\n" + m.queryErr.Error()))
		m.queryVP.GotoTop()
		return
	}
	if m.queryResult == nil {
		m.queryVP.SetContent(styleMutedText.Render("Press 'i' or Enter to write a query/command."))
		return
	}
	dur := m.queryResult.duration.Round(time.Millisecond)
	if m.queryResult.rawOutput != "" {
		header := styleMutedText.Render(fmt.Sprintf("Executed in %s  •  c: copy output", dur))
		m.queryVP.SetContent(header + "\n\n" + m.queryResult.rawOutput)
		m.queryVP.GotoTop()
		return
	}
	if !m.queryResult.isSelect {
		m.queryVP.SetContent(styleToastOK.Render(fmt.Sprintf("✓ Query executed (%d row(s) affected) in %s", m.queryResult.affected, dur)))
		m.queryVP.GotoTop()
		return
	}
	w := max(24, m.queryVP.Width)
	tableStr, totalW := formatCompactTableWithOffset(m.queryResult.cols, m.queryResult.rows, w, m.queryXOffset)
	m.queryTotalW = totalW
	scrollInfo := ""
	if totalW > w {
		scrollInfo = fmt.Sprintf("  •  col offset %d (</>: h-scroll, 0: reset)", m.queryXOffset)
	}
	header := styleMutedText.Render(fmt.Sprintf("%d row(s) returned in %s (max 200 shown)%s", len(m.queryResult.rows), dur, scrollInfo))
	m.queryVP.SetContent(header + "\n\n" + tableStr)
	m.queryVP.GotoTop()
}

func (m dashboardModel) renderTopHeader() string {
	runningCount := 0
	for _, e := range m.entries {
		if e.running {
			runningCount++
		}
	}

	dockerBadge := styleBadgeRun.Render("● runtime ok")
	if m.dockerErr != nil {
		dockerBadge = styleErrorText.Render("✗ runtime unavailable")
	}

	summary := styleMutedText.Render(fmt.Sprintf("%d/%d running", runningCount, len(m.entries)))
	left := fmt.Sprintf("%s  %s  %s", styleHeader.Render(" xmdb "), dockerBadge, summary)
	right := styleMutedText.Render("Ctrl+P Palette  •  ? Help")

	if m.width <= 0 {
		return left
	}
	gap := m.width - lipgloss.Width(left) - lipgloss.Width(right) - 1
	if gap >= 2 {
		return left + strings.Repeat(" ", gap) + right
	}
	if lipgloss.Width(left) > m.width {
		return ansi.Truncate(left, max(20, m.width-1), "…")
	}
	return left
}

func (m dashboardModel) View() string {
	header := m.renderTopHeader()

	stacked, leftW, leftH, rightW, rightH := m.layoutDimensions()
	leftPane := m.renderLeftPane(leftW, leftH)
	rightPane := m.renderRightPane(rightW, rightH)

	var body string
	if stacked {
		body = lipgloss.JoinVertical(lipgloss.Left, leftPane, rightPane)
	} else {
		body = lipgloss.JoinHorizontal(lipgloss.Top, leftPane, rightPane)
	}

	footer := m.renderFooter()
	base := lipgloss.JoinVertical(lipgloss.Left, header, body, footer)

	if m.confirmMode != "" {
		if sel := m.selected(); sel != nil {
			return renderOverlay(base, renderConfirmModal(m.confirmMode, sel.db, sel.running, m.width), m.width, m.height)
		}
	}

	switch m.modal {
	case modalHelp:
		return renderOverlay(base, renderHelpModal(m.width), m.width, m.height)
	case modalBackup:
		name := ""
		if sel := m.selected(); sel != nil {
			name = sel.db.Name
		}
		return renderOverlay(base, renderBackupModal(name, m.backupInput, m.width), m.width, m.height)
	case modalRestore:
		name := ""
		if sel := m.selected(); sel != nil {
			name = sel.db.Name
		}
		return renderOverlay(base, renderRestoreModal(name, m.restoreState, m.width), m.width, m.height)
	case modalCreate:
		if m.createWizard != nil {
			w := min(74, max(48, m.width-6))
			box := styleModal.Width(w).Render(m.createWizard.ViewContent(w - 6))
			return renderOverlay(base, box, m.width, m.height)
		}
	case modalClone:
		name := ""
		if sel := m.selected(); sel != nil {
			name = sel.db.Name
		}
		return renderOverlay(base, renderCloneModal(name, m.cloneState, m.width), m.width, m.height)
	case modalExport:
		name := ""
		if sel := m.selected(); sel != nil {
			name = sel.db.Name
		}
		return renderOverlay(base, renderExportModal(name, m.exportState, m.width), m.width, m.height)
	case modalSnapshots:
		return renderOverlay(base, renderSnapshotsModal(m.snapshotState, m.width), m.width, m.height)
	case modalDoctor:
		return renderOverlay(base, renderDoctorModal(m.doctorState, m.width), m.width, m.height)
	case modalEditDB:
		return renderOverlay(base, renderEditDBModal(m.editDBState, m.width), m.width, m.height)
	case modalRowInspect:
		return renderOverlay(base, renderRowInspectModal(m.rowInspectState, m.width), m.width, m.height)
	case modalSaveQuery:
		return renderOverlay(base, renderSaveQueryModal(m.saveQueryState, m.width), m.width, m.height)
	case modalSnippets:
		return renderOverlay(base, renderSnippetsModal(m.snippetsState, m.width), m.width, m.height)
	case modalPalette:
		return renderOverlay(base, renderPaletteModal(m.paletteState, m.width), m.width, m.height)
	case modalActivityLog:
		return renderOverlay(base, renderActivityLogModal(m), m.width, m.height)
	}
	return base
}

func (m dashboardModel) renderLeftPane(width, height int) string {
	innerW := max(16, width-4)
	vis := m.leftVisibleLines()
	end := min(len(m.rows), m.leftOffset+vis)

	var scrollArrows string
	if m.leftOffset > 0 {
		scrollArrows += "▲"
	}
	if end < len(m.rows) {
		scrollArrows += "▼"
	}

	title := lipgloss.NewStyle().Bold(true).Foreground(colorPrimary).Render("Databases")
	// The pane's number key sits at the right edge of the header line,
	// sharing the row with the scroll arrows when they are visible.
	right := paneKeycap(1)
	if scrollArrows != "" {
		right = styleMutedText.Render(scrollArrows) + " " + right
	}
	gap := max(1, innerW-lipgloss.Width(title)-lipgloss.Width(right))
	title += strings.Repeat(" ", gap) + right

	var b strings.Builder
	b.WriteString(title + "\n")

	if m.filtering {
		b.WriteString(m.filterInput.View() + "\n")
	} else if q := strings.TrimSpace(m.filterInput.Value()); q != "" {
		b.WriteString(styleMutedText.Render("Filter: "+q+" (Esc)") + "\n")
	}
	b.WriteString("\n")

	if len(m.rows) == 0 {
		if len(m.entries) == 0 {
			b.WriteString(styleMutedText.Render("No databases yet.\n") + renderKeycapHints([]keyHint{{key: "n", label: "create"}}))
		} else {
			b.WriteString(styleMutedText.Render("No databases match filter.\n") + renderKeycapHints([]keyHint{{key: "Esc", label: "clear"}}))
		}
	} else {
		for i := m.leftOffset; i < end; i++ {
			r := m.rows[i]
			var line string
			if r.isGroup {
				arrow := "▼"
				if m.collapsedGroups[r.group] {
					arrow = "▶"
				}
				label := fmt.Sprintf("%s %s (%d/%d)", arrow, r.group, r.runningCount, r.count)
				if lipgloss.Width(label) > innerW {
					label = ansi.Truncate(label, innerW-1, "…")
				}
				if i == m.cursor {
					line = styleSelectedRow.Width(innerW).Render(label)
				} else {
					line = styleGroupHeader.Render(label)
				}
			} else if r.entry != nil {
				e := r.entry
				dot := "○"
				if e.running {
					dot = "●"
				}
				rightPlain := fmt.Sprintf("%s:%d", providerShortTag(e.db.Provider), e.db.Port)
				nameBudget := max(4, innerW-lipgloss.Width(rightPlain)-5)
				name := e.db.Name
				if lipgloss.Width(name) > nameBudget {
					name = ansi.Truncate(name, max(1, nameBudget-1), "…")
				}
				gap := max(1, innerW-lipgloss.Width(name)-lipgloss.Width(rightPlain)-4)

				if i == m.cursor {
					rowText := fmt.Sprintf("  %s %s%s%s", dot, name, strings.Repeat(" ", gap), rightPlain)
					line = styleSelectedRow.Width(innerW).Render(rowText)
				} else {
					badge := styleBadgeStop.Render("○")
					if e.running {
						badge = styleBadgeRun.Render("●")
					}
					styledRight := providerBadge(e.db.Provider) + styleMutedText.Render(fmt.Sprintf(":%d", e.db.Port))
					line = fmt.Sprintf("  %s %s%s%s", badge, name, strings.Repeat(" ", gap), styledRight)
				}
			}
			b.WriteString(line + "\n")
		}
	}

	paneStyle := stylePane
	if m.focusPane == 0 {
		paneStyle = stylePaneFocused
	}
	return paneStyle.Width(width).Height(height).Render(b.String())
}

func (m dashboardModel) tabLabels() []string {
	switch m.selectedEngineKind() {
	case providers.EngineKV:
		return []string{"Info", "Logs", "Keys", "Console"}
	case providers.EngineDocument:
		return []string{"Info", "Logs", "Collections", "Query"}
	default:
		return []string{"Info", "Logs", "Tables", "Query"}
	}
}

// paneKeycap renders the number keycap that names a pane's focus key: "1" for
// the sidebar, "2" for the right pane — matching the number navigation keys.
// Both panes draw it right-aligned at the edge of their header line.
func paneKeycap(pane int) string {
	return styleKeycap.Render(fmt.Sprintf("%d", pane))
}

func (m dashboardModel) renderRightPane(width, height int) string {
	tabs := m.tabLabels()
	var tabParts []string
	for i, t := range tabs {
		if i == m.activeTab {
			tabParts = append(tabParts, styleTabActive.Render(t))
		} else {
			tabParts = append(tabParts, styleTabInactive.Render(t))
		}
	}
	innerW := max(20, width-4)
	// The pane's number key sits at the right edge of the tab bar; tab
	// clicks still map from the left edge (see tui_mouse.go).
	tabLine := strings.Join(tabParts, " ")
	keycap := paneKeycap(2)
	if gap := innerW - lipgloss.Width(tabLine) - lipgloss.Width(keycap); gap >= 1 {
		tabLine += strings.Repeat(" ", gap) + keycap
	} else {
		tabLine += "  " + keycap
	}
	tabBar := tabLine + "\n" + styleTabDivider.Render(strings.Repeat("─", innerW))

	paneStyle := stylePane
	if m.focusPane == 1 {
		paneStyle = stylePaneFocused
	}

	if row := m.selectedRow(); row != nil && row.isGroup {
		var gb strings.Builder
		gb.WriteString(tabBar + "\n\n")
		var groupBody strings.Builder
		groupBody.WriteString(styleGroupHeader.Render("Group: "+row.group) + "\n")
		groupBody.WriteString(styleMutedText.Render(fmt.Sprintf("%d database(s)  •  %d running", row.count, row.runningCount)) + "\n\n")
		for _, e := range m.groupEntries(row.group) {
			badge := styleBadgeStop.Render("○ stopped")
			if e.running {
				badge = styleBadgeRun.Render("● running")
			}
			fmt.Fprintf(&groupBody, "  %s  %-22s  %s\n", badge, e.db.Name, providerBadge(e.db.Provider)+styleMutedText.Render(fmt.Sprintf(":%d", e.db.Port)))
		}
		gb.WriteString(styleSectionCard.Width(max(30, innerW-2)).Render(strings.TrimRight(groupBody.String(), "\n")) + "\n\n")
		gb.WriteString(renderKeycapHints([]keyHint{
			{key: "Enter/Space", label: "collapse/expand"},
			{key: "s", label: "start/stop group"},
		}))
		return paneStyle.Width(width).Height(height).Render(gb.String())
	}

	sel := m.selected()
	if sel == nil {
		content := tabBar + "\n\n" + styleMutedText.Render("Select a database from the list, or press ") + styleKeycap.Render("n") + styleMutedText.Render(" to create one.")
		return paneStyle.Width(width).Height(height).Render(content)
	}

	var body string
	switch m.activeTab {
	case 0:
		body = m.renderInfoTab(sel)
	case 1:
		body = m.renderLogsTab()
	case 2:
		body = m.renderTablesTab()
	case 3:
		body = m.renderQueryTab()
	}

	content := tabBar + "\n\n" + body
	return paneStyle.Width(width).Height(height).Render(content)
}

func (m *dashboardModel) refreshInfoViewport() {
	sel := m.selected()
	if sel == nil {
		m.infoVP.SetContent("")
		return
	}
	w := max(24, m.infoVP.Width)
	m.infoVP.SetContent(m.buildInfoContent(sel, w))
}

func (m dashboardModel) buildInfoContent(e *dbEntry, innerW int) string {
	db := e.db
	cardW := max(26, innerW-2)

	statusStr := styleBadgeStop.Render("○ stopped")
	if e.running {
		statusStr = styleBadgeRun.Render("● running")
	}

	provLabel := fmt.Sprintf("%s (%s)", db.Provider, db.Version)
	if db.Preset != "" {
		provLabel += fmt.Sprintf(" [%s]", db.Preset)
	}

	var overview strings.Builder
	overview.WriteString(styleSectionTitle.Render("Overview & Connection") + "\n")
	overview.WriteString(styleLabel.Render("Name:") + " " + lipgloss.NewStyle().Bold(true).Foreground(colorBright).Render(db.Name) + "\n")
	overview.WriteString(styleLabel.Render("Provider:") + " " + providerBadge(db.Provider) + " " + provLabel + "\n")
	overview.WriteString(styleLabel.Render("Group:") + " " + service.GroupLabel(db.Group) + "\n")
	overview.WriteString(styleLabel.Render("Status:") + " " + statusStr + "\n")
	overview.WriteString(styleLabel.Render("Endpoint:") + " " + fmt.Sprintf("127.0.0.1:%d", db.Port))
	if !e.running {
		overview.WriteString("\n" + styleMutedText.Render("Tip: press 's' in Sidebar to start container"))
	}
	if e.connStr != "" {
		overview.WriteString("\n\n" + styleMutedText.Render("Connection String (press 'c' to copy):") + "\n")
		overview.WriteString(styleConnBox.Width(max(20, cardW-4)).Render(e.connStr))
	}

	pass := "•••••••••••• " + styleMutedText.Render("(press 'p' to reveal)")
	if m.showPassword {
		pass = db.GetPassword()
	}

	var creds strings.Builder
	creds.WriteString(styleSectionTitle.Render("Credentials") + "\n")
	if m.selectedEngineKind() != providers.EngineKV {
		creds.WriteString(styleLabel.Render("Database:") + " " + db.DatabaseName + "\n")
	}
	creds.WriteString(styleLabel.Render("User:") + " " + db.GetUsername() + "\n")
	creds.WriteString(styleLabel.Render("Password:") + " " + pass)

	var runtimeSec strings.Builder
	runtimeSec.WriteString(styleSectionTitle.Render("Runtime & Storage") + "\n")
	if db.CustomImage != "" {
		runtimeSec.WriteString(styleLabel.Render("Image:") + " " + db.CustomImage + "\n")
	}
	runtimeSec.WriteString(styleLabel.Render("Container:") + " " + db.ContainerName + "\n")
	runtimeSec.WriteString(styleLabel.Render("Volume:") + " " + db.VolumeName + "\n")
	runtimeSec.WriteString(styleLabel.Render("Created:") + " " + db.CreatedAt.Format("2006-01-02 15:04"))

	if e.running {
		runtimeSec.WriteString("\n\n" + renderLiveMetricsCard(m.metrics[db.Name]))
	}

	return strings.Join([]string{
		styleSectionCard.Width(cardW).Render(overview.String()),
		styleSectionCard.Width(cardW).Render(creds.String()),
		styleSectionCard.Width(cardW).Render(runtimeSec.String()),
	}, "\n")
}

func (m dashboardModel) renderInfoTab(e *dbEntry) string {
	// Keep infoVP synchronized in case View() is called without prior refreshInfoViewport().
	w := max(24, m.infoVP.Width)
	if m.infoVP.Width <= 0 {
		w = 48
	}
	content := m.buildInfoContent(e, w)
	if m.infoVP.Height <= 0 {
		return content
	}
	vp := m.infoVP
	vp.SetContent(content)
	return vp.View()
}

func (m dashboardModel) renderLogsTab() string {
	var b strings.Builder
	followBadge := stylePillMuted.Render("PAUSED")
	if m.logFollow {
		followBadge = stylePillSuccess.Render("LIVE")
	}
	pct := ""
	if m.logsVP.TotalLineCount() > m.logsVP.Height {
		pct = fmt.Sprintf("  •  %3.0f%%", m.logsVP.ScrollPercent()*100)
	}
	status := fmt.Sprintf("%s  •  f: follow  •  /: search%s", followBadge, pct)
	if m.logSearching {
		status = m.logSearchInput.View()
	} else if m.logSearchQuery != "" {
		status = fmt.Sprintf("search: %q (%d matches, n/N: jump, Esc: clear)%s", m.logSearchQuery, len(m.logMatchLines), pct)
	}
	b.WriteString(styleMutedText.Render(status) + "\n")
	if m.detailLoading {
		b.WriteString(lipgloss.NewStyle().Foreground(colorWarning).Render(m.spinner.View() + " Loading logs..."))
		return b.String()
	}
	if sel := m.selected(); sel != nil && !sel.running && strings.TrimSpace(m.detailLogs) == "" {
		b.WriteString(styleMutedText.Render("Container is stopped and has no cached logs. Press 's' in Sidebar to start."))
		return b.String()
	}
	b.WriteString(m.logsVP.View())
	return b.String()
}

func (m dashboardModel) renderTablesTab() string {
	if m.detailLoading {
		return lipgloss.NewStyle().Foreground(colorWarning).Render(m.spinner.View() + " Loading tables & schema...")
	}
	if sel := m.selected(); sel != nil && !sel.running {
		return styleMutedText.Render("Database is stopped. Press 's' in Sidebar to start and inspect schema & data.")
	}
	if m.detailErr != nil {
		return styleErrorText.Render(m.detailErr.Error())
	}

	kind := m.selectedEngineKind()
	if kind != providers.EngineSQL {
		var b strings.Builder
		if m.selectedTable != "" {
			status := "Esc: back  •  ↑/↓: scroll  •  Q: query"
			if kind == providers.EngineDocument {
				status = "Esc: back  •  ,/.: page  •  W: JSON filter  •  Q: query"
			}
			b.WriteString(styleMutedText.Render(status) + "\n")
			if m.explorerFiltering {
				b.WriteString("Filter: " + m.explorerFilterInput.View() + "\n")
			}
			if m.tableDetailLoading || m.tableDetail == nil {
				b.WriteString(lipgloss.NewStyle().Foreground(colorWarning).Render(m.spinner.View() + " Loading details..."))
			} else {
				b.WriteString(m.tableDetailVP.View())
			}
			return b.String()
		}
		itemLabel := "keys"
		if kind == providers.EngineDocument {
			itemLabel = "collections"
		}
		if len(m.detailTables) == 0 {
			return styleMutedText.Render(fmt.Sprintf("(no %s found — press 'r' to refresh)", itemLabel))
		}
		b.WriteString(styleMutedText.Render("Enter: inspect  •  Q: query  •  /: filter  •  r: refresh") + "\n")
		if m.tableFiltering {
			b.WriteString("Filter: " + m.tableFilterInput.View() + "\n")
		} else if q := strings.TrimSpace(m.tableFilterInput.Value()); q != "" {
			b.WriteString(styleMutedText.Render("Filter: "+q+" (Esc to clear)") + "\n")
		}
		b.WriteString(m.tableOverviewVP.View())
		return b.String()
	}

	viewBadge := stylePillMuted.Render("LIST")
	if m.tableViewDiagram {
		viewBadge = stylePillActive.Render("ERD")
	}
	fieldsBadge := stylePillMuted.Render("FIELDS:OFF")
	if m.tableShowFields {
		fieldsBadge = stylePillSuccess.Render("FIELDS:ON")
	}

	if m.selectedTable != "" {
		var b strings.Builder
		status := fmt.Sprintf("%s %s  •  Enter: inspect row  •  ,/.: page  •  W: filter  •  o: sort  •  Esc: back", viewBadge, fieldsBadge)
		b.WriteString(styleMutedText.Render(status) + "\n")
		if m.explorerFiltering {
			b.WriteString("WHERE: " + m.explorerFilterInput.View() + "\n")
		}
		if m.tableDetailLoading || m.tableDetail == nil {
			b.WriteString(lipgloss.NewStyle().Foreground(colorWarning).Render(m.spinner.View() + " Loading table details..."))
		} else {
			b.WriteString(m.tableDetailVP.View())
		}
		return b.String()
	}
	if len(m.detailTables) == 0 {
		return styleMutedText.Render("(no tables found — open Query tab [4] to create tables or run migrations)")
	}
	var b strings.Builder
	if m.tableViewDiagram {
		zoomLabel := "100%"
		switch m.erdZoom {
		case 0:
			zoomLabel = "50%"
		case 2:
			zoomLabel = "150%"
		}
		zoomBadge := stylePillMuted.Render("ZOOM:" + zoomLabel)
		hint := "+/-: zoom  •  Shift+Arrows: pan  •  v: view  •  f: fields"
		if m.erdLayout != nil && m.erdLayout.canvas != nil {
			vw, vh := m.erdViewSize()
			if m.erdLayout.canvas.w <= vw && m.erdLayout.canvas.h <= vh {
				hint = "+/-: zoom  •  diagram fits the pane — zoom in (+) to pan  •  v: view  •  f: fields"
			}
		}
		if !m.erdFollow {
			hint += "  •  free pan — 0: recenter"
		}
		status := fmt.Sprintf("%s %s %s  •  Arrows: move  •  %s", viewBadge, fieldsBadge, zoomBadge, hint)
		b.WriteString(styleMutedText.Render(status) + "\n")
		if m.erdLayout != nil && m.erdLayout.canvas != nil {
			w := max(24, m.tableOverviewVP.Width)
			h := max(4, m.tableOverviewVP.Height)
			selTbl := ""
			if m.tableCursor >= 0 && m.tableCursor < len(m.detailTables) {
				selTbl = m.detailTables[m.tableCursor]
			}
			fkLine := formatTableRelationsSummary(selTbl, m.tableSchema, w)
			canvasH := h
			if fkLine != "" && h > 5 {
				canvasH = h - 1
			}
			b.WriteString(m.erdLayout.canvas.renderWindow(m.erdXOffset, m.erdYOffset, w, canvasH))
			if fkLine != "" && h > 5 {
				b.WriteString("\n" + fkLine)
			}
		}
	} else {
		status := fmt.Sprintf("%s %s  •  Enter: inspect  •  Q: query  •  /: filter  •  v: view  •  f: fields", viewBadge, fieldsBadge)
		b.WriteString(styleMutedText.Render(status) + "\n")
		if m.tableFiltering {
			b.WriteString("Filter: " + m.tableFilterInput.View() + "\n")
		} else if q := strings.TrimSpace(m.tableFilterInput.Value()); q != "" {
			b.WriteString(styleMutedText.Render("Filter: "+q+" (Esc to clear)") + "\n")
		}
		b.WriteString(m.tableOverviewVP.View())
	}
	return b.String()
}

func (m dashboardModel) renderQueryTab() string {
	var b strings.Builder
	kind := m.selectedEngineKind()
	editorW := max(24, m.queryVP.Width)

	modeBadge := stylePillMuted.Render("READY")
	hint := "i/Enter: edit  •  Ctrl+S: save  •  Ctrl+O: snippets"
	if kind == providers.EngineSQL {
		hint += "  •  E: EXPLAIN"
	}
	if m.queryResult != nil && m.queryResult.isSelect {
		hint += "  •  e: export  •  c: copy JSON"
		if m.queryTotalW > editorW {
			hint += "  •  </>: h-scroll"
		}
	}

	if m.queryInput.Focused() {
		modeBadge = stylePillActive.Render("EDITING")
		hint = "Ctrl+R/F5: run  •  Ctrl+S: save  •  Ctrl+O: snippets  •  ↑/↓: history  •  Esc: done"
		b.WriteString(styleEditorFocused.Width(max(20, editorW-2)).Render(m.queryInput.View()) + "\n")
	} else if kind == providers.EngineSQL && strings.TrimSpace(m.queryInput.Value()) != "" {
		b.WriteString(styleEditorBlurred.Width(max(20, editorW-2)).Render(highlightSQL(m.queryInput.Value())) + "\n")
	} else {
		b.WriteString(styleEditorBlurred.Width(max(20, editorW-2)).Render(m.queryInput.View()) + "\n")
	}

	b.WriteString(modeBadge + "  " + styleMutedText.Render(hint) + "\n\n")
	if m.queryLoading {
		b.WriteString(lipgloss.NewStyle().Foreground(colorWarning).Render(m.spinner.View() + " Executing query..."))
	} else if m.queryResult == nil && m.queryErr == nil {
		if sel := m.selected(); sel != nil && !sel.running {
			b.WriteString(styleMutedText.Render("Database is stopped. Press 's' in Sidebar to start before running queries."))
		} else {
			b.WriteString(styleMutedText.Render("Results will appear here."))
		}
	} else {
		b.WriteString(m.queryVP.View())
	}
	return b.String()
}

func (m dashboardModel) renderBusySummary() string {
	var parts []string
	parts = append(parts, m.busy)
	if m.busyHasPct {
		parts = append(parts, fmt.Sprintf("%s %.0f%%", progress.RenderBar(m.busyPct, 12), m.busyPct))
	}
	if m.busyDetail != "" {
		parts = append(parts, "("+m.busyDetail+")")
	}
	if !m.busyStartedAt.IsZero() {
		if elapsed := time.Since(m.busyStartedAt); elapsed >= 2*time.Second {
			if elapsed < time.Minute {
				parts = append(parts, fmt.Sprintf("%.0fs", elapsed.Seconds()))
			} else {
				parts = append(parts, fmt.Sprintf("%dm%02ds", int(elapsed.Minutes()), int(elapsed.Seconds())%60))
			}
		}
	}
	parts = append(parts, "[a: log]")
	return strings.Join(parts, " ")
}

func (m dashboardModel) renderFooter() string {
	var statusLine string
	if m.busy != "" {
		statusLine = lipgloss.NewStyle().Foreground(colorWarning).Render("  " + m.spinner.View() + " " + m.renderBusySummary())
	} else if m.toast != "" {
		if m.toastIsErr {
			statusLine = styleToastErr.Render("  ✗ " + m.toast)
		} else {
			statusLine = styleToastOK.Render("  ✓ " + m.toast)
		}
	}

	ctxLabel, hints := m.footerContextHints()
	help := renderResponsiveFooterBar(ctxLabel, hints, m.width)
	if statusLine != "" {
		return statusLine + "\n" + help
	}
	return help
}

func renderResponsiveFooterBar(ctxLabel string, hints []keyHint, maxWidth int) string {
	prefix := "  " + styleContextPill.Render(ctxLabel)
	if maxWidth <= 0 {
		return prefix + "  " + renderKeycapHints(hints)
	}
	var out strings.Builder
	out.WriteString(prefix)
	curW := lipgloss.Width(prefix)
	for _, h := range hints {
		chip := "  " + styleKeycap.Render(h.key) + " " + styleKeyLabel.Render(h.label)
		cw := lipgloss.Width(chip)
		if curW+cw > maxWidth-1 {
			break
		}
		out.WriteString(chip)
		curW += cw
	}
	return out.String()
}

func (m dashboardModel) footerContextHints() (string, []keyHint) {
	if m.focusPane == 0 {
		return "[1 Sidebar]", []keyHint{
			{key: "↑/↓", label: "nav"},
			{key: "s", label: "start/stop"},
			{key: "n", label: "new"},
			{key: "E", label: "edit"},
			{key: "S", label: "snap"},
			{key: "C", label: "clone"},
			{key: "x", label: "shell"},
			{key: "d", label: "del"},
			{key: "Ctrl+P", label: "palette"},
			{key: "?", label: "help"},
			{key: "q", label: "quit"},
		}
	}

	switch m.activeTab {
	case 0:
		return "[2 Info]", []keyHint{
			{key: "c", label: "copy conn"},
			{key: "p", label: "password"},
			{key: "S", label: "snapshots"},
			{key: "E", label: "edit"},
			{key: "D", label: "doctor"},
			{key: "Tab/S-Tab", label: "tab"},
			{key: "Ctrl+P", label: "palette"},
			{key: "?", label: "help"},
		}
	case 1:
		return "[2 Logs]", []keyHint{
			{key: "↑/↓", label: "scroll"},
			{key: "f", label: "follow"},
			{key: "/", label: "search"},
			{key: "n/N", label: "match"},
			{key: "Tab/S-Tab", label: "tab"},
			{key: "Ctrl+P", label: "palette"},
			{key: "?", label: "help"},
		}
	case 2:
		if m.selectedTable != "" {
			return "[2 Table Detail]", []keyHint{
				{key: "↑/↓", label: "row"},
				{key: "Enter", label: "inspect"},
				{key: ",/.", label: "page"},
				{key: "W", label: "filter"},
				{key: "o", label: "sort"},
				{key: "Q", label: "query"},
				{key: "Esc", label: "back"},
				{key: "?", label: "help"},
			}
		}
		if m.tableViewDiagram && m.selectedEngineKind() == providers.EngineSQL {
			return "[2 Tables ERD]", []keyHint{
				{key: "Arrows", label: "select"},
				{key: "+/-", label: "zoom"},
				{key: "Shift+Arrows", label: "pan"},
				{key: "Enter", label: "explore"},
				{key: "Q", label: "query"},
				{key: "v", label: "view"},
				{key: "?", label: "help"},
			}
		}
		return "[2 Tables]", []keyHint{
			{key: "↑/↓", label: "select"},
			{key: "/", label: "filter"},
			{key: "Enter", label: "explore"},
			{key: "Q", label: "query"},
			{key: "1/Esc", label: "sidebar"},
			{key: "Ctrl+P", label: "palette"},
			{key: "?", label: "help"},
		}
	case 3:
		return "[2 Query]", []keyHint{
			{key: "i/Enter", label: "edit"},
			{key: "Ctrl+S", label: "save"},
			{key: "Ctrl+O", label: "snippets"},
			{key: "E", label: "EXPLAIN"},
			{key: "e", label: "export"},
			{key: "c", label: "copy"},
			{key: "Ctrl+P", label: "palette"},
			{key: "?", label: "help"},
		}
	default:
		return "[2 Dashboard]", []keyHint{
			{key: "1/Esc", label: "sidebar"},
			{key: "Tab/S-Tab", label: "tab"},
			{key: "Ctrl+P", label: "palette"},
			{key: "?", label: "help"},
			{key: "q", label: "quit"},
		}
	}
}

func (m dashboardModel) footerHelpText() string {
	ctxLabel, hints := m.footerContextHints()
	parts := make([]string, 0, len(hints))
	for _, h := range hints {
		parts = append(parts, h.key+": "+h.label)
	}
	return "  " + ctxLabel + " " + strings.Join(parts, "  •  ")
}

// RunDashboard launches the interactive TUI dashboard.
func RunDashboard(runtimeMode string, openShell func(string) error) {
	m := newDashboardModel()
	m.runtimeMode = runtimeMode
	m.openShell = openShell
	p := tea.NewProgram(
		m,
		tea.WithAltScreen(),
		tea.WithMouseCellMotion(),
	)
	if _, err := p.Run(); err != nil {
		fmt.Printf("Error running TUI dashboard: %v\n", err)
	}
}

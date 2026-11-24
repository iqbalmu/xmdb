package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/iqbalmu/xmdb/internal/progress"
)

func TestDashboardProgressStreamAndActivityLog(t *testing.T) {
	m := newDashboardModel()
	m.width = 120
	m.height = 36
	m.busy = ""

	m.startBusy("Creating 'mydb' (postgres)...")

	// Step event
	next, _ := m.Update(msgProgressEvent{ev: progress.Event{
		Kind:    progress.KindStep,
		Message: "Pulling image postgres:16...",
		Time:    time.Now(),
	}})
	m = next.(dashboardModel)
	if m.busy != "Pulling image postgres:16..." {
		t.Fatalf("expected busy to update to step message, got %q", m.busy)
	}

	// Progress event with percentage
	next, _ = m.Update(msgProgressEvent{ev: progress.Event{
		Kind:       progress.KindProgress,
		Message:    "Pulling image postgres:16...",
		Detail:     "50.0 MB / 100.0 MB",
		Percent:    50,
		HasPercent: true,
		Time:       time.Now(),
	}})
	m = next.(dashboardModel)
	if !m.busyHasPct || m.busyPct != 50 {
		t.Fatalf("expected 50%% progress, got %v (%.1f)", m.busyHasPct, m.busyPct)
	}
	summary := m.renderBusySummary()
	if !strings.Contains(summary, "50%") || !strings.Contains(summary, "[a: log]") {
		t.Fatalf("unexpected busy summary: %q", summary)
	}

	// Detailed log event
	next, _ = m.Update(msgProgressEvent{ev: progress.Event{
		Kind:    progress.KindLog,
		Message: "[abc123] Downloading 50.0 MB / 100.0 MB",
		Time:    time.Now(),
	}})
	m = next.(dashboardModel)

	// Open activity modal with 'a'
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	m = next.(dashboardModel)
	if m.modal != modalActivityLog {
		t.Fatalf("expected modalActivityLog, got %v", m.modal)
	}
	view := renderActivityLogModal(m)
	if !strings.Contains(view, "Activity & Progress Log") || !strings.Contains(view, "[abc123] Downloading") {
		t.Fatalf("expected activity log modal to contain detailed log line, got:\n%s", view)
	}

	// Close with 'a'
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	m = next.(dashboardModel)
	if m.modal != modalNone {
		t.Fatalf("expected modalNone after closing, got %v", m.modal)
	}

	// Error in msgActionDone auto-opens activity log
	next, _ = m.Update(msgActionDone{err: errors.New("pull failed")})
	m = next.(dashboardModel)
	if m.modal != modalActivityLog {
		t.Fatalf("expected activity log modal to auto-open on error, got %v", m.modal)
	}
}

func TestDashboardPaneLoadingIndicators(t *testing.T) {
	m := newDashboardModel()
	m.detailLoading = true
	m.activeTab = 1
	if out := m.renderLogsTab(); !strings.Contains(out, "Loading logs...") {
		t.Fatalf("expected logs loading indicator, got %q", out)
	}
	m.activeTab = 2
	if out := m.renderTablesTab(); !strings.Contains(out, "Loading tables & schema...") {
		t.Fatalf("expected tables loading indicator, got %q", out)
	}
	m.queryLoading = true
	if out := m.renderQueryTab(); !strings.Contains(out, "Executing query...") {
		t.Fatalf("expected query loading indicator, got %q", out)
	}
}

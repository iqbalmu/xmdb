package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/iqbalmu/xmdb/internal/progress"
)

const maxActivityEntries = 800

type msgProgressEvent struct {
	ev progress.Event
}

type activityEntry struct {
	time  time.Time
	kind  string // "op", "step", "progress", "done", "log", "error"
	text  string
	extra string
}

type activityLogState struct {
	entries []activityEntry
	vp      viewport.Model
	follow  bool
}

func newActivityLogState() activityLogState {
	vp := viewport.New(76, 18)
	return activityLogState{
		vp:     vp,
		follow: true,
	}
}

func withProgressChan(ctx context.Context, ch chan<- msgProgressEvent) context.Context {
	if ch == nil {
		return ctx
	}
	return progress.WithSink(ctx, func(ev progress.Event) {
		select {
		case ch <- msgProgressEvent{ev: ev}:
		default:
			// Drop if channel is full to avoid blocking background operations.
		}
	})
}

func waitForProgressCmd(ch <-chan msgProgressEvent) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		ev, ok := <-ch
		if !ok {
			return nil
		}
		return ev
	}
}

func (m *dashboardModel) startBusy(label string) {
	m.busy = label
	m.busyDetail = ""
	m.busyPct = 0
	m.busyHasPct = false
	m.busyStartedAt = time.Now()
	m.appendActivity(activityEntry{
		time: time.Now(),
		kind: "op",
		text: label,
	})
}

func (m *dashboardModel) clearBusy() {
	m.busy = ""
	m.busyDetail = ""
	m.busyPct = 0
	m.busyHasPct = false
	m.busyStartedAt = time.Time{}
}

func (m *dashboardModel) appendActivity(entry activityEntry) {
	if entry.time.IsZero() {
		entry.time = time.Now()
	}
	m.activity.entries = append(m.activity.entries, entry)
	if len(m.activity.entries) > maxActivityEntries {
		drop := len(m.activity.entries) - maxActivityEntries
		m.activity.entries = m.activity.entries[drop:]
	}
	m.refreshActivityViewport()
}

func (m *dashboardModel) handleProgressEvent(ev progress.Event) {
	switch ev.Kind {
	case progress.KindStep:
		m.busy = ev.Message
		m.busyDetail = ""
		m.busyPct = 0
		m.busyHasPct = false
		m.appendActivity(activityEntry{
			time: ev.Time,
			kind: "step",
			text: ev.Message,
		})

	case progress.KindProgress:
		if ev.Message != "" {
			m.busy = ev.Message
		}
		m.busyDetail = ev.Detail
		m.busyPct = ev.Percent
		m.busyHasPct = ev.HasPercent

		var parts []string
		if ev.HasPercent {
			parts = append(parts, fmt.Sprintf("%.0f%%", ev.Percent))
		}
		if ev.Detail != "" {
			parts = append(parts, ev.Detail)
		}
		m.appendActivity(activityEntry{
			time:  ev.Time,
			kind:  "progress",
			text:  ev.Message,
			extra: strings.Join(parts, " "),
		})

	case progress.KindDone:
		m.appendActivity(activityEntry{
			time: ev.Time,
			kind: "done",
			text: ev.Message,
		})

	case progress.KindLog:
		m.appendActivity(activityEntry{
			time: ev.Time,
			kind: "log",
			text: ev.Message,
		})

	case progress.KindError:
		m.appendActivity(activityEntry{
			time: ev.Time,
			kind: "error",
			text: ev.Message,
		})
	}
}

func (m *dashboardModel) refreshActivityViewport() {
	if len(m.activity.entries) == 0 {
		m.activity.vp.SetContent(styleMutedText.Render("  No progress activity recorded in this session yet."))
		return
	}
	lines := make([]string, 0, len(m.activity.entries))
	for _, e := range m.activity.entries {
		ts := styleMutedText.Render(e.time.Format("15:04:05"))
		switch e.kind {
		case "op":
			if len(lines) > 0 {
				lines = append(lines, "")
			}
			lines = append(lines, lipgloss.NewStyle().Bold(true).Foreground(colorPrimary).Render(fmt.Sprintf("── %s (%s) ──", e.text, e.time.Format("15:04:05"))))
		case "step":
			lines = append(lines, fmt.Sprintf("  %s %s %s", ts, lipgloss.NewStyle().Foreground(colorWarning).Render("▶"), e.text))
		case "progress":
			detail := e.text
			if e.extra != "" {
				detail += " " + styleMutedText.Render("["+e.extra+"]")
			}
			lines = append(lines, fmt.Sprintf("  %s %s %s", ts, styleMutedText.Render("·"), detail))
		case "done":
			lines = append(lines, fmt.Sprintf("  %s %s %s", ts, styleToastOK.Render("✓"), e.text))
		case "error":
			lines = append(lines, fmt.Sprintf("  %s %s %s", ts, styleToastErr.Render("✗"), e.text))
		case "log":
			lines = append(lines, fmt.Sprintf("  %s   %s", ts, styleMutedText.Render("│ "+e.text)))
		}
	}
	m.activity.vp.SetContent(strings.Join(lines, "\n"))
	if m.activity.follow {
		m.activity.vp.GotoBottom()
	}
}

func (m *dashboardModel) openActivityModal() {
	w := min(100, max(54, m.width-8))
	h := min(26, max(12, m.height-8))
	m.activity.vp.Width = max(40, w-6)
	m.activity.vp.Height = max(6, h-6)
	m.refreshActivityViewport()
	m.modal = modalActivityLog
}

func handleActivityLogKey(m dashboardModel, msg tea.KeyMsg) (dashboardModel, tea.Cmd) {
	switch msg.String() {
	case "esc", "a":
		m.modal = modalNone
		return m, nil
	case "f":
		m.activity.follow = !m.activity.follow
		if m.activity.follow {
			m.activity.vp.GotoBottom()
		}
		return m, nil
	case "c":
		m.activity.entries = nil
		m.refreshActivityViewport()
		return m, nil
	case "g":
		m.activity.follow = false
		m.activity.vp.GotoTop()
		return m, nil
	case "G":
		m.activity.follow = true
		m.activity.vp.GotoBottom()
		return m, nil
	default:
		var cmd tea.Cmd
		m.activity.vp, cmd = m.activity.vp.Update(msg)
		if msg.String() == "up" || msg.String() == "k" || msg.String() == "pgup" {
			m.activity.follow = false
		}
		return m, cmd
	}
}

func renderActivityLogModal(m dashboardModel) string {
	w := min(100, max(54, m.width-8))
	var b strings.Builder

	title := styleModalTitle.Render("Activity & Progress Log")
	followBadge := stylePillMuted.Render("PAUSED")
	if m.activity.follow {
		followBadge = stylePillSuccess.Render("LIVE")
	}
	b.WriteString(title + "  " + followBadge + "\n")

	if m.busy != "" {
		b.WriteString(lipgloss.NewStyle().Foreground(colorWarning).Render("Active: "+m.spinner.View()+" "+m.renderBusySummary()) + "\n")
	}
	b.WriteString("\n")
	b.WriteString(m.activity.vp.View() + "\n\n")
	b.WriteString(renderKeycapHints([]keyHint{
		{key: "↑/↓", label: "scroll"},
		{key: "g/G", label: "top/bottom"},
		{key: "f", label: "follow"},
		{key: "c", label: "clear"},
		{key: "a/Esc", label: "close"},
	}))

	return styleModal.Width(w).Render(b.String())
}

package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/iqbalmu/xmdb/internal/state"
)

// visibleWindow computes the [start, end) slice of items to show in a scrollable
// list so that cursor always stays inside the visible window.
func visibleWindow(total, cursor, maxShow int) (start, end int) {
	if total <= 0 || maxShow <= 0 {
		return 0, 0
	}
	if total <= maxShow {
		return 0, total
	}
	if cursor < 0 {
		cursor = 0
	}
	if cursor >= total {
		cursor = total - 1
	}
	start = cursor - maxShow/2
	if start < 0 {
		start = 0
	}
	if start+maxShow > total {
		start = total - maxShow
	}
	return start, start + maxShow
}

// scrollWindowIndicator returns a compact indicator like "showing 4–13 of 20 ▲▼".
func scrollWindowIndicator(start, end, total int) string {
	if total <= 0 || (start == 0 && end >= total) {
		return ""
	}
	var arrows strings.Builder
	if start > 0 {
		arrows.WriteString("▲")
	}
	if end < total {
		arrows.WriteString("▼")
	}
	return styleMutedText.Render(fmt.Sprintf("  %d–%d of %d %s", start+1, end, total, arrows.String()))
}

// renderOverlay composites modalBox centered over a dimmed snapshot of baseView.
func renderOverlay(baseView, modalBox string, width, height int) string {
	if width <= 0 || height <= 0 {
		return modalBox
	}
	if strings.TrimSpace(baseView) == "" {
		return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, modalBox,
			lipgloss.WithWhitespaceChars(" "),
		)
	}

	rawBg := strings.Split(baseView, "\n")
	plainBg := make([]string, height)
	for i := 0; i < height; i++ {
		var line string
		if i < len(rawBg) {
			line = ansi.Strip(rawBg[i])
		}
		w := lipgloss.Width(line)
		if w > width {
			line = ansi.Truncate(line, width, "")
		} else if w < width {
			line += strings.Repeat(" ", width-w)
		}
		plainBg[i] = line
	}

	modalLines := strings.Split(modalBox, "\n")
	mh := len(modalLines)
	mw := 0
	for _, ml := range modalLines {
		if w := lipgloss.Width(ml); w > mw {
			mw = w
		}
	}

	top := max(0, (height-mh)/2)
	left := max(0, (width-mw)/2)

	out := make([]string, height)
	for y := 0; y < height; y++ {
		bgLine := plainBg[y]
		if y >= top && y < top+mh {
			ml := modalLines[y-top]
			mlW := lipgloss.Width(ml)
			if mlW < mw {
				ml += strings.Repeat(" ", mw-mlW)
			}
			leftSeg := ""
			if left > 0 {
				leftSeg = styleBackdropDim.Render(ansi.Cut(bgLine, 0, left))
			}
			rightStart := left + mw
			rightSeg := ""
			if rightStart < width {
				rightSeg = styleBackdropDim.Render(ansi.Cut(bgLine, rightStart, width))
			}
			out[y] = leftSeg + ml + rightSeg
		} else {
			out[y] = styleBackdropDim.Render(bgLine)
		}
	}
	return strings.Join(out, "\n")
}

// renderConfirmModal renders a focused destructive confirmation modal for remove / reset.
func renderConfirmModal(confirmMode string, db *state.Database, running bool, width int) string {
	w := min(64, max(44, width-8))
	var b strings.Builder

	if confirmMode == "reset" {
		b.WriteString(styleModalTitleWarning.Render(fmt.Sprintf("Reset Database '%s'", db.Name)) + "\n\n")
		b.WriteString(styleWarningText.Render("This will wipe all data and re-initialize the database.") + "\n\n")
		b.WriteString(styleMutedText.Render("  • A safety auto-snapshot will be saved first\n"))
		b.WriteString(styleMutedText.Render(fmt.Sprintf("  • Port 127.0.0.1:%d and credentials will be preserved\n", db.Port)))
		b.WriteString(styleMutedText.Render(fmt.Sprintf("  • Engine: %s (%s)\n", db.Provider, db.Version)))
		b.WriteString("\n" + renderKeycapHints([]keyHint{
			{key: "y", label: "confirm reset"},
			{key: "n / Esc", label: "cancel"},
		}))
		return styleModalWarning.Width(w).Render(b.String())
	}

	b.WriteString(styleModalTitleDanger.Render(fmt.Sprintf("Remove Database '%s'", db.Name)) + "\n\n")
	b.WriteString(styleErrorText.Render("This action cannot be undone.") + "\n\n")
	if running {
		b.WriteString(styleMutedText.Render("  • Stops running container: " + db.ContainerName + "\n"))
	} else {
		b.WriteString(styleMutedText.Render("  • Removes container: " + db.ContainerName + "\n"))
	}
	if db.VolumeName != "" {
		b.WriteString(styleMutedText.Render("  • Permanently deletes volume: " + db.VolumeName + "\n"))
	}
	b.WriteString(styleMutedText.Render("  • Removes local xmdb metadata\n"))
	b.WriteString("\n" + renderKeycapHints([]keyHint{
		{key: "y", label: "permanently remove"},
		{key: "n / Esc", label: "cancel"},
	}))
	return styleModalDanger.Width(w).Render(b.String())
}

type keyHint struct {
	key   string
	label string
}

func renderKeycapHints(hints []keyHint) string {
	parts := make([]string, 0, len(hints))
	for _, h := range hints {
		parts = append(parts, styleKeycap.Render(h.key)+" "+styleKeyLabel.Render(h.label))
	}
	return strings.Join(parts, "  ")
}

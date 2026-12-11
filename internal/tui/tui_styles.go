package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

var (
	colorPrimary   = lipgloss.Color("39")  // bright cyan/blue
	colorAccent    = lipgloss.Color("212") // magenta/pink
	colorSuccess   = lipgloss.Color("42")  // green
	colorWarning   = lipgloss.Color("214") // amber
	colorDanger    = lipgloss.Color("196") // red
	colorMuted     = lipgloss.Color("241") // gray
	colorSubtle    = lipgloss.Color("238") // dark border
	colorHighlight = lipgloss.Color("236") // selected row bg
	colorBright    = lipgloss.Color("15")  // bright white

	styleHeader = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorBright).
			Background(lipgloss.Color("24")).
			Padding(0, 1)

	stylePane = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colorSubtle).
			Padding(0, 1)

	stylePaneFocused = lipgloss.NewStyle().
				Border(lipgloss.RoundedBorder()).
				BorderForeground(colorPrimary).
				Padding(0, 1)

	styleSelectedRow = lipgloss.NewStyle().
				Bold(true).
				Foreground(colorBright).
				Background(colorHighlight)

	styleGroupHeader = lipgloss.NewStyle().
				Bold(true).
				Foreground(colorAccent)

	styleTabActive = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorBright).
			Background(lipgloss.Color("24")).
			Padding(0, 1)

	styleTabInactive = lipgloss.NewStyle().
				Foreground(colorMuted).
				Padding(0, 1)

	styleTabDivider = lipgloss.NewStyle().
			Foreground(colorSubtle)

	styleSectionCard = lipgloss.NewStyle().
				Border(lipgloss.RoundedBorder()).
				BorderForeground(colorSubtle).
				Padding(0, 1)

	styleSectionTitle = lipgloss.NewStyle().
				Bold(true).
				Foreground(colorAccent)

	styleConnBox = lipgloss.NewStyle().
			Border(lipgloss.NormalBorder()).
			BorderForeground(colorSubtle).
			Foreground(colorSuccess).
			Padding(0, 1)

	styleLabel = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("250")).
			Width(14)

	styleMutedText   = lipgloss.NewStyle().Foreground(colorMuted)
	styleSubtleText  = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	styleErrorText   = lipgloss.NewStyle().Bold(true).Foreground(colorDanger)
	styleWarningText = lipgloss.NewStyle().Bold(true).Foreground(colorWarning)
	styleToastOK     = lipgloss.NewStyle().Bold(true).Foreground(colorSuccess)
	styleToastErr    = lipgloss.NewStyle().Bold(true).Foreground(colorDanger)
	styleBadgeRun    = lipgloss.NewStyle().Bold(true).Foreground(colorSuccess)
	styleBadgeStop   = lipgloss.NewStyle().Foreground(colorMuted)
	styleNullValue   = lipgloss.NewStyle().Italic(true).Foreground(colorMuted)

	stylePillActive = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorBright).
			Background(lipgloss.Color("24")).
			Padding(0, 1)

	stylePillSuccess = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color("0")).
				Background(colorSuccess).
				Padding(0, 1)

	stylePillWarning = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color("0")).
				Background(colorWarning).
				Padding(0, 1)

	stylePillMuted = lipgloss.NewStyle().
			Foreground(lipgloss.Color("250")).
			Background(colorHighlight).
			Padding(0, 1)

	styleSearchMatch = lipgloss.NewStyle().
				Bold(true).
				Foreground(lipgloss.Color("0")).
				Background(colorWarning)

	styleModal = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colorPrimary).
			Padding(1, 2)

	styleModalDanger = lipgloss.NewStyle().
				Border(lipgloss.RoundedBorder()).
				BorderForeground(colorDanger).
				Padding(1, 2)

	styleModalWarning = lipgloss.NewStyle().
				Border(lipgloss.RoundedBorder()).
				BorderForeground(colorWarning).
				Padding(1, 2)

	styleModalTitle = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorPrimary)

	styleModalTitleDanger = lipgloss.NewStyle().
				Bold(true).
				Foreground(colorDanger)

	styleModalTitleWarning = lipgloss.NewStyle().
				Bold(true).
				Foreground(colorWarning)

	styleBackdropDim = lipgloss.NewStyle().
				Foreground(lipgloss.Color("239"))

	styleContextPill = lipgloss.NewStyle().
				Bold(true).
				Foreground(colorPrimary)

	styleKeycap = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("252")).
			Background(colorHighlight).
			Padding(0, 1)

	styleKeyLabel = lipgloss.NewStyle().
			Foreground(colorMuted)

	styleEditorFocused = lipgloss.NewStyle().
				Border(lipgloss.RoundedBorder()).
				BorderForeground(colorPrimary).
				Padding(0, 1)

	styleEditorBlurred = lipgloss.NewStyle().
				Border(lipgloss.RoundedBorder()).
				BorderForeground(colorSubtle).
				Padding(0, 1)

	styleLogError = lipgloss.NewStyle().Foreground(colorDanger)
	styleLogWarn  = lipgloss.NewStyle().Foreground(colorWarning)
)

// Data grid styles. colorSecondary is a grey that keeps 4.5:1 on dark
// terminal backgrounds, where the muted 241 used for hints drops to 3.5:1.
var (
	colorSecondary = lipgloss.Color("248")
	colorOnPrimary = lipgloss.Color("0")

	styleGridSecondary  = lipgloss.NewStyle().Foreground(colorSecondary)
	styleGridNull       = lipgloss.NewStyle().Italic(true).Foreground(colorSecondary)
	styleGridRowNum     = lipgloss.NewStyle().Foreground(colorSecondary)
	styleGridBorder     = lipgloss.NewStyle().Foreground(colorSecondary)
	styleGridHeaderName = lipgloss.NewStyle().Bold(true).Foreground(colorPrimary)
	styleGridHeaderType = lipgloss.NewStyle().Foreground(colorSecondary)
	styleGridCell       = lipgloss.NewStyle()

	styleGridRowText       = lipgloss.NewStyle().Bold(true).Foreground(colorBright).Background(colorHighlight)
	styleGridRowNull       = lipgloss.NewStyle().Italic(true).Foreground(colorBright).Background(colorHighlight)
	styleGridRowNumSel     = styleGridRowText
	styleGridRowBorder     = lipgloss.NewStyle().Foreground(colorSecondary).Background(colorHighlight)
	styleGridCellFocus     = lipgloss.NewStyle().Bold(true).Foreground(colorOnPrimary).Background(colorPrimary)
	styleGridCellFocusNull = styleGridCellFocus.Italic(true)

	styleGridError = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("203"))
)

// providerBadge returns a compact styled provider tag (e.g. PG, MY, RD, MG).
func providerBadge(provider string) string {
	switch strings.ToLower(provider) {
	case "postgres", "postgresql":
		return lipgloss.NewStyle().Bold(true).Foreground(colorPrimary).Render("PG")
	case "mysql":
		return lipgloss.NewStyle().Bold(true).Foreground(colorWarning).Render("MY")
	case "mariadb":
		return lipgloss.NewStyle().Bold(true).Foreground(colorAccent).Render("MA")
	case "redis":
		return lipgloss.NewStyle().Bold(true).Foreground(colorDanger).Render("RD")
	case "valkey":
		return lipgloss.NewStyle().Bold(true).Foreground(colorDanger).Render("VK")
	case "mongodb", "mongo":
		return lipgloss.NewStyle().Bold(true).Foreground(colorSuccess).Render("MG")
	default:
		tag := strings.ToUpper(provider)
		if len(tag) > 3 {
			tag = tag[:3]
		}
		return styleMutedText.Render(tag)
	}
}

// providerShortTag returns the plain unstyled 2-3 char tag for width math / selected rows.
func providerShortTag(provider string) string {
	switch strings.ToLower(provider) {
	case "postgres", "postgresql":
		return "PG"
	case "mysql":
		return "MY"
	case "mariadb":
		return "MA"
	case "redis":
		return "RD"
	case "valkey":
		return "VK"
	case "mongodb", "mongo":
		return "MG"
	default:
		tag := strings.ToUpper(provider)
		if len(tag) > 3 {
			tag = tag[:3]
		}
		return tag
	}
}

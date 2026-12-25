package ui

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Colors follow the Friendly web theme, adjusted for text contrast on light and dark terminals. SetTheme and LoadTheme
// pick them.
var (
	ColorPrimary color.Color
	ColorMuted   color.Color
	ColorDanger  color.Color
	ColorBorder  color.Color
	ColorVisual  color.Color
)

var (
	MutedStyle  lipgloss.Style
	AccentStyle lipgloss.Style
	DangerStyle lipgloss.Style
	BoldStyle   = lipgloss.NewStyle().Bold(true)
)

var (
	// inputStyle frames text inputs. The focused one gets a highlighted border.
	inputStyle        lipgloss.Style
	inputFocusedStyle lipgloss.Style
	chipStyle         lipgloss.Style

	// listMarker marks every line of the selected item. Unselected items get an indent of the same width.
	listMarker string
	// inactiveMarker marks the selected item of a list that doesn't have the keys
	inactiveMarker string
	// selection is the escape sequence of the background behind the selected item
	selection string
)

func init() {
	SetTheme(true)
}

// colors are the theme colors for one terminal background, as hex strings or ANSI numbers. Selection is the background
// of the selected item, and visual colors the editor's mode name in visual mode.
type colors struct {
	primary, muted, danger, border, selection, visual string
}

// lightColors and darkColors are the default themes for light and dark terminal backgrounds.
var (
	lightColors = colors{
		primary: "#0060D0", muted: "#646464", danger: "#C4391D", border: "#C8C8C8", selection: "#E8EDF9",
		visual: "#7A3EC8",
	}
	darkColors = colors{
		primary: "#6E8BFF", muted: "#B4B4B4", danger: "#F0715A", border: "#4E4E4E", selection: "#232A3B",
		visual: "#B48CFF",
	}
)

// palette holds the theme as hex strings for libraries that take colors as strings, like glamour.
var palette struct {
	dark    bool
	primary string
	muted   string
}

// SetTheme picks the default colors for dark or light terminal background. Call it before building the UI, since
// rendered text keeps the colors it was rendered with.
func SetTheme(dark bool) {
	c := lightColors
	if dark {
		c = darkColors
	}

	apply(dark, c)
}

func apply(dark bool, c colors) {
	palette.dark = dark
	palette.primary = c.primary
	palette.muted = c.muted

	ColorPrimary = lipgloss.Color(c.primary)
	ColorMuted = lipgloss.Color(c.muted)
	ColorDanger = lipgloss.Color(c.danger)
	ColorBorder = lipgloss.Color(c.border)
	ColorVisual = lipgloss.Color(c.visual)

	MutedStyle = lipgloss.NewStyle().Foreground(ColorMuted)
	AccentStyle = lipgloss.NewStyle().Foreground(ColorPrimary).Bold(true)
	DangerStyle = lipgloss.NewStyle().Foreground(ColorDanger)

	inputStyle = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(ColorBorder).Padding(0, 1)
	inputFocusedStyle = inputStyle.BorderForeground(ColorPrimary)
	listMarker = lipgloss.NewStyle().Foreground(ColorPrimary).Render("▎ ")
	inactiveMarker = lipgloss.NewStyle().Foreground(ColorBorder).Render("▎ ")
	chipStyle = lipgloss.NewStyle().Background(lipgloss.Color(c.selection)).Padding(0, 1)
	selection = ansi.Style{}.BackgroundColor(lipgloss.Color(c.selection)).String()
}

// Highlight puts the selection background behind line, padded to width. A reset inside the line would end the
// background early, so the background starts again after each one. Lipgloss writes the short reset, and chroma writes
// the long one in code blocks.
func Highlight(line string, width int) string {
	line += strings.Repeat(" ", max(width-lipgloss.Width(line), 0))
	resets := strings.NewReplacer(ansi.ResetStyle, ansi.ResetStyle+selection, "\x1b[0m", "\x1b[0m"+selection)
	return selection + resets.Replace(line) + ansi.ResetStyle
}

// Fields renders "key: value" lines with muted keys. It skips pairs with an empty value.
func Fields(pairs ...string) string {
	var lines []string
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			lines = append(lines, MutedStyle.Render(pairs[i]+": ")+pairs[i+1])
		}
	}

	return strings.Join(lines, "\n")
}

// Frozen returns a muted " (frozen)" to put after the nickname of a frozen user, or "" when frozen is false.
func Frozen(frozen bool) string {
	if !frozen {
		return ""
	}

	return MutedStyle.Render(" (frozen)")
}

// Empty centers title in a width by height area, with key k and desc below it as a hint. Screens show it when they
// have nothing to list.
func Empty(width, height int, title, k, desc string) string {
	// an unbound key has no hint
	if k == "" {
		return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, BoldStyle.Render(title))
	}

	hint := AccentStyle.Render(k) + MutedStyle.Render(" "+desc)
	return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center,
		lipgloss.JoinVertical(lipgloss.Center, BoldStyle.Render(title), "", hint))
}

// Chips renders labels as chips, wrapped to width.
func Chips(labels []string, width int) string {
	var lines []string
	line := ""
	for _, label := range labels {
		chip := chipStyle.Render(ansi.Truncate(label, max(width-2, 1), "…"))
		if line != "" && lipgloss.Width(line)+1+lipgloss.Width(chip) > width {
			lines = append(lines, line)
			line = ""
		}

		if line != "" {
			line += " "
		}
		line += chip
	}

	return strings.Join(append(lines, line), "\n")
}

// Rule renders a horizontal line width cells wide.
func Rule(width int) string {
	return lipgloss.NewStyle().Foreground(ColorBorder).Render(strings.Repeat("─", max(width, 0)))
}

// Box frames body in a rounded border of color c, with title set into the top border.
func Box(title, body string, c color.Color) string {
	border := lipgloss.NewStyle().Foreground(c)
	rest := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder(), false, true, true, true).
		BorderForeground(c).
		Padding(0, 1).
		Render(body)

	inner := lipgloss.Width(rest) - 2
	// an empty title still has style codes
	if lipgloss.Width(title) > 0 {
		title = " " + ansi.Truncate(title, max(inner-3, 0), "…") + " "
	}

	fill := strings.Repeat("─", max(inner-1-lipgloss.Width(title), 0))
	return border.Render("╭─") + title + border.Render(fill+"╮") + "\n" + rest
}

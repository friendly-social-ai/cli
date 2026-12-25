package ui

import (
	"strings"

	"charm.land/glamour/v2"
	"charm.land/glamour/v2/ansi"
	"charm.land/glamour/v2/styles"
)

// renderLimit is the number of rendered texts Markdown keeps.
const renderLimit = 2048

// Markdown renders markdown with glamour in the theme colors. It keeps a renderer for each wrap width and the texts it
// rendered. Like the web, it keeps single line breaks, turns emoji shortcodes into emoji and shows LaTeX math, here as
// Unicode.
type Markdown struct {
	style     ansi.StyleConfig
	renderers map[int]*glamour.TermRenderer
	rendered  map[rendering]string
	// older holds the texts of the last full cache that no one asked for since
	older map[rendering]string
}

// rendering identifies a rendered text.
type rendering struct {
	text  string
	width int
}

// NewMarkdown creates Markdown in the colors that SetTheme picked.
func NewMarkdown() *Markdown {
	style := styles.LightStyleConfig
	if palette.dark {
		style = styles.DarkStyleConfig
	}

	// text sits inside the program layout, so it gets no margins, no blank lines around it and no color of its own
	style.Document.BlockPrefix, style.Document.BlockSuffix = "", ""
	style.Document.Color = nil
	style.Document.Margin = new(uint)

	primary, muted := palette.primary, palette.muted
	style.Heading.Color = &primary
	style.H1.Color, style.H1.BackgroundColor = &primary, nil
	style.H1.Suffix = ""
	// color and bold set headings apart, so they don't show their marks
	for _, heading := range []*ansi.StyleBlock{&style.H1, &style.H2, &style.H3, &style.H4, &style.H5, &style.H6} {
		heading.Prefix = ""
	}
	style.LinkText.Color = &primary
	style.Link.Color = &muted

	return &Markdown{
		style:     style,
		renderers: make(map[int]*glamour.TermRenderer),
		rendered:  make(map[rendering]string),
	}
}

// Render returns text rendered as markdown and wrapped to width, or text itself when it fails to render.
func (m *Markdown) Render(text string, width int) string {
	id := rendering{text: text, width: width}
	if out, ok := m.rendered[id]; ok {
		return out
	}

	if out, ok := m.older[id]; ok {
		return m.keep(id, out)
	}

	renderer, ok := m.renderers[width]
	if !ok {
		var err error
		renderer, err = glamour.NewTermRenderer(
			glamour.WithStyles(m.style),
			glamour.WithWordWrap(width),
			glamour.WithPreservedNewLines(),
			glamour.WithEmoji())
		if err != nil {
			return text
		}

		m.renderers[width] = renderer
	}

	// a tab takes no cells when measured, and the program renderer drops it
	out, err := renderer.Render(mathText(strings.ReplaceAll(text, "\t", "    ")))
	if err != nil {
		return text
	}

	return m.keep(id, strings.Trim(out, "\n"))
}

// keep caches out. A full cache becomes the older one. Texts used again move to the new cache, and the next full cache
// drops the rest.
func (m *Markdown) keep(id rendering, out string) string {
	if len(m.rendered) >= renderLimit {
		m.older, m.rendered = m.rendered, make(map[rendering]string)
	}

	m.rendered[id] = out
	return out
}

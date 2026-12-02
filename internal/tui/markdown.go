package tui

import (
	"fmt"
	"image/color"
	"strings"

	"charm.land/glamour/v2"
	"charm.land/glamour/v2/styles"
	"github.com/charmbracelet/x/ansi"
)

type renderedMessage struct {
	source, text string
	width        int
}

// Slots are message indexes. The draft and proposal share the preview slot.
// Polls and spinner ticks reuse the render until the text or width changes.
func (m *Model) markdown(slot int, source string, width int) string {
	width = max(1, width)
	if entry, ok := m.rendered[slot]; ok && entry.width == width && entry.source == source {
		return entry.text
	}
	doc := clean(strings.ReplaceAll(source, "\t", "    "))
	style := styles.DarkStyleConfig
	r, g, b, _ := m.theme.background.RGBA()
	if (299*r+587*g+114*b)/1000 > 0x8000 {
		style = styles.LightStyleConfig
	}
	hex := func(c color.Color) string {
		r, g, b, _ := c.RGBA()
		return fmt.Sprintf("#%02x%02x%02x", r>>8, g>>8, b>>8)
	}
	body, accent := hex(m.theme.primary), hex(m.theme.accent)
	zero := uint(0)
	style.Document.Margin = &zero
	style.Document.BlockPrefix, style.Document.BlockSuffix = "", ""
	style.Document.Color, style.Link.Color, style.LinkText.Color = &body, &accent, &accent
	renderer, err := glamour.NewTermRenderer(glamour.WithStyles(style), glamour.WithWordWrap(max(24, width)), glamour.WithTableWrap(true), glamour.WithPreservedNewLines())
	if err == nil {
		if text, err := renderer.Render(doc); err == nil {
			doc = strings.Trim(text, "\n")
		}
	}
	text := ansi.Wrap(doc, width, " ")
	if m.rendered == nil {
		m.rendered = make(map[int]renderedMessage)
	}
	m.rendered[slot] = renderedMessage{source: source, width: width, text: text}
	return text
}

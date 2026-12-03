package tui

import (
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strconv"

	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/textarea"
	lg "charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/gomnium/gomlin/internal/client"
	gc "github.com/gomnium/gomnium/config"
	"github.com/gomnium/gomnium/config/koanf"
)

// Theme is local to a dashboard. Two clients can use different palettes
// while connected to the same server.
type Theme struct {
	background, primary, accent, muted  color.Color
	footerBackground, footerText        color.Color
	backdrop, success, warning, failure color.Color
}

func DefaultTheme() Theme {
	return Theme{
		background: lg.Color("#14191F"), primary: lg.Color("#D8DCDF"),
		accent: lg.Color("#68DCD9"), muted: lg.Color("#859097"),
		footerBackground: lg.Color("#68DCD9"), footerText: lg.Color("#10262A"),
		backdrop: lg.Color("#606970"), success: lg.Color("#008000"), warning: lg.Color("#FFB454"), failure: lg.Color("#FF807B"),
	}
}

type ClientConfig struct {
	Theme      Theme
	Connection client.Connection
}

func defaultClientConfigPath() (string, error) {
	current := ""
	nativeDir, nativeErr := os.UserConfigDir()
	if nativeErr == nil {
		current = filepath.Join(nativeDir, "gomlin", "client.json")
		if _, err := os.Stat(current); !os.IsNotExist(err) {
			return current, err
		}
	}
	legacyDir := os.Getenv("XDG_CONFIG_HOME")
	if legacyDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return current, nativeErr
		}
		legacyDir = filepath.Join(home, ".config")
	}
	return filepath.Join(legacyDir, "gomlin-v2", "client.json"), nil
}

// An explicit path must exist. With no override, the standard client file is optional.
func LoadClientConfig(path string) (ClientConfig, error) {
	optional := path == ""
	if optional {
		var err error
		path, err = defaultClientConfigPath()
		if err != nil {
			return ClientConfig{}, err
		}
	}
	src, err := koanf.New(koanf.Options{
		Files: []koanf.File{{Path: path, Format: "json", Optional: optional, MaxBytes: 64 << 10}},
		// Normalize the obsolete value before strict decoding.
		Overrides: map[string]any{"layout": ""},
	})
	if err != nil {
		return ClientConfig{}, err
	}
	cfg, err := gc.Load[struct {
		Server       string            `koanf:"server"`
		TokenFile    string            `koanf:"token_file"`
		Theme        map[string]string `koanf:"theme"`
		LegacyLayout string            `koanf:"layout"` // Accepted for compatibility and ignored.
	}](src, nil)
	if err != nil {
		return ClientConfig{}, fmt.Errorf("client config %s: %w", path, err)
	}
	t := DefaultTheme()
	fields := map[string]*color.Color{
		"background": &t.background, "primary": &t.primary, "accent": &t.accent, "muted": &t.muted,
		"footer_background": &t.footerBackground, "footer_text": &t.footerText,
		"backdrop": &t.backdrop, "success": &t.success, "warning": &t.warning, "error": &t.failure,
	}
	for name, value := range cfg.Theme {
		field, ok := fields[name]
		if !ok {
			return ClientConfig{}, fmt.Errorf("%s: unknown theme color %q", path, name)
		}
		if len(value) != 7 || value[0] != '#' {
			return ClientConfig{}, fmt.Errorf("%s: theme.%s requires #RRGGBB", path, name)
		}
		if _, err := strconv.ParseUint(value[1:], 16, 24); err != nil {
			return ClientConfig{}, fmt.Errorf("%s: theme.%s requires #RRGGBB", path, name)
		}
		*field = lg.Color(value)
	}
	return ClientConfig{Theme: t, Connection: client.Connection{Server: cfg.Server, TokenFile: cfg.TokenFile}}, nil
}

func (t Theme) highlight() lg.Style { return lg.NewStyle().Foreground(t.accent).Bold(true) }

func (t Theme) editor() textarea.Model {
	input := textarea.New()
	input.ShowLineNumbers = false
	input.Prompt = ""
	input.CharLimit = 0
	styles := input.Styles()
	for _, state := range []*textarea.StyleState{&styles.Focused, &styles.Blurred} {
		state.Base = lg.NewStyle().Foreground(t.primary)
		state.CursorLine = lg.NewStyle()
		state.Text = state.Base
		state.Placeholder = lg.NewStyle().Foreground(t.muted)
		state.EndOfBuffer = lg.NewStyle().Foreground(t.background)
		state.Selection = lg.NewStyle().Foreground(t.footerText).Background(t.footerBackground)
	}
	styles.Cursor.Color = t.primary
	input.SetStyles(styles)
	return input
}

func (t Theme) picker() list.Model {
	d := list.NewDefaultDelegate()
	s := &d.Styles
	s.NormalTitle = s.NormalTitle.Foreground(t.primary)
	s.NormalDesc = s.NormalDesc.Foreground(t.muted)
	s.SelectedTitle = s.SelectedTitle.Foreground(t.accent).BorderForeground(t.accent)
	s.SelectedDesc = s.SelectedDesc.Foreground(t.primary).BorderForeground(t.accent)
	s.DimmedTitle = s.DimmedTitle.Foreground(t.muted)
	s.DimmedDesc = s.DimmedDesc.Foreground(t.muted)
	s.FilterMatch = s.FilterMatch.Foreground(t.accent)
	p := list.New(nil, d, 60, 12)
	filter := p.FilterInput.Styles()
	filter.Focused.Text = lg.NewStyle().Foreground(t.primary)
	filter.Focused.Prompt = t.highlight()
	filter.Focused.Placeholder = lg.NewStyle().Foreground(t.muted)
	filter.Blurred = filter.Focused
	filter.Cursor.Color = t.primary
	p.FilterInput.SetStyles(filter)
	p.Styles.NoItems = p.Styles.NoItems.Foreground(t.muted)
	p.Styles.ArabicPagination = p.Styles.ArabicPagination.Foreground(t.muted)
	p.Paginator.ActiveDot = p.Styles.ActivePaginationDot.Foreground(t.accent).String()
	p.Paginator.InactiveDot = p.Styles.InactivePaginationDot.Foreground(t.muted).String()
	return p
}

// Compose once, then recolor everything outside the topmost dialog,
// except for the dashboard attention indicator.
func (t Theme) screen(base string, boxes []string, attention image.Rectangle, w, h int) string {
	w, h = max(1, w), max(1, h)
	layers := []*lg.Layer{lg.NewLayer(base)}
	active := image.Rect(0, 0, w, h)
	for i, box := range boxes {
		l := lg.NewLayer(box)
		x, y := max(0, (w-l.Width())/2), max(0, (h-l.Height())/2)
		active = image.Rect(x, y, x+l.Width(), y+l.Height())
		layers = append(layers, l.X(x).Y(y).Z(i+1))
	}
	canvas := lg.NewCanvas(w, h)
	canvas.Compose(lg.NewCompositor(layers...))
	shade := uv.Style{Fg: t.backdrop, Bg: t.background}
	for y := range h {
		for x := range w {
			cell := canvas.CellAt(x, y)
			if cell.Width == 0 { // continuation of a wide grapheme
				continue
			}
			point := image.Pt(x, y)
			if !point.In(active) && !point.In(attention) {
				cell.Style = shade
				continue
			}
			if cell.Style.Bg == nil {
				cell.Style.Bg = t.background
			}
			if cell.Style.Fg == nil {
				cell.Style.Fg = t.primary
			}
		}
	}
	return canvas.Render()
}

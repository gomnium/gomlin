package tui

import (
	"fmt"
	"image/color"
	"math/rand/v2"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/gomnium/gomlin/internal/blocks"
)

type arcade struct {
	game       *blocks.Game
	generation uint64
}

type arcadeTick struct{ generation uint64 }

const (
	arcadeMinWidth  = 26
	arcadeMinHeight = 19
)

func (m *Model) arcadeTooSmall() bool {
	return m.w < arcadeMinWidth || m.h < arcadeMinHeight
}

func (m *Model) arcadePlaying() bool {
	if m.page != "arcade" || m.helpOpen || m.arcadeTooSmall() {
		return false
	}
	state := m.arcade.game.State()
	return !state.Paused && !state.Over
}

func (m *Model) arcadeTick() tea.Cmd {
	if !m.arcadePlaying() {
		return nil
	}
	generation := m.arcade.generation
	return tea.Tick(m.arcade.game.Interval(), func(time.Time) tea.Msg { return arcadeTick{generation} })
}

func (m *Model) openArcade() tea.Cmd {
	if m.arcade.game == nil {
		m.arcade.game = blocks.New(func() int { return rand.IntN(7) })
	}
	m.page = "arcade"
	m.arcade.generation++
	if m.arcadeTooSmall() {
		m.arcade.game.Pause()
	}
	return m.arcadeTick()
}

func (m *Model) arcadeKey(key string) tea.Cmd {
	switch key {
	case quitKey:
		return tea.Quit
	case backKey, "1", "2", "3":
		m.arcade.game.Pause()
		m.arcade.generation++
		m.page = ""
		if key != backKey {
			m.tab, m.row = int(key[0]-'1'), 0
		}
		return nil
	}
	if m.arcadeTooSmall() {
		return nil
	}
	m.arcade.game.Input(key)
	if key == "p" || key == "r" {
		m.arcade.generation++
		return m.arcadeTick()
	}
	return nil
}

var arcadePieceColors = [...]color.Color{
	nil, lg.Color("#57D6E5"), lg.Color("#F2CF66"), lg.Color("#BA93F5"),
	lg.Color("#66D4A1"), lg.Color("#F08098"), lg.Color("#7AA7F8"), lg.Color("#F4AC69"),
}

type arcadeScale int

const (
	arcadeCompact    arcadeScale = 1 // one terminal column and half a row per cell
	arcadeTall       arcadeScale = 2 // two terminal columns and one row per cell
	arcadeTallHeight             = 26
)

func arcadeBlend(from, to color.Color, percent uint32) color.Color {
	a, b := color.NRGBAModel.Convert(from).(color.NRGBA), color.NRGBAModel.Convert(to).(color.NRGBA)
	mix := func(x, y uint8) uint8 {
		return uint8((uint32(x)*(100-percent) + uint32(y)*percent) / 100)
	}
	return color.NRGBA{R: mix(a.R, b.R), G: mix(a.G, b.G), B: mix(a.B, b.B), A: 255}
}

func (t Theme) arcadeTiles(scale arcadeScale, empty color.Color, over bool) [8][8]string {
	palette := arcadePieceColors
	palette[0] = empty
	for i := 1; i < len(palette); i++ {
		if over {
			palette[i] = color.GrayModel.Convert(arcadeBlend(t.background, t.muted, 55))
		} else {
			palette[i] = arcadeBlend(palette[i], t.background, 15)
		}
	}
	var tiles [8][8]string
	for top := range tiles {
		for bottom := range tiles[top] {
			style := lg.NewStyle().Background(palette[bottom])
			switch {
			case top == 0 && bottom == 0:
				tiles[top][bottom] = style.Render(strings.Repeat(" ", int(scale)))
			case scale == arcadeTall:
				// The highlight gives each full-sized cell a visible edge,
				// including where two pieces of the same color touch.
				highlight := arcadeBlend(palette[top], t.primary, 35)
				if over {
					highlight = color.GrayModel.Convert(highlight)
				}
				tiles[top][bottom] = style.Foreground(highlight).Render("▔") +
					style.Foreground(arcadeBlend(palette[top], highlight, 55)).Render("▔")
			case top == bottom:
				tiles[top][bottom] = style.Foreground(palette[top]).Render("█")
			default:
				tiles[top][bottom] = style.Foreground(palette[top]).Render("▀")
			}
		}
	}
	return tiles
}

func (m *Model) arcadeView() string {
	w, h := min(46, max(1, m.w)), min(arcadeMinHeight, max(1, m.h))
	t := m.theme
	if m.arcadeTooSmall() {
		return t.dialog("Gomlin Blocks", "Resize to at least 26 × 19 to play.", "Esc back", m.helpHint(), w, min(6, h), false)
	}

	s := m.arcade.game.State()
	scale, rowsPerLine := arcadeCompact, 2
	if m.h >= arcadeTallHeight && m.w >= 44 {
		scale, rowsPerLine, h = arcadeTall, 1, arcadeTallHeight
	}
	fieldWidth := blocks.Width * int(scale)
	wide := m.w >= 36
	if scale == arcadeCompact {
		w = min(36, w)
	}
	well := arcadeBlend(t.background, t.primary, 6)
	tiles := t.arcadeTiles(scale, well, s.Over)
	board := s.Board
	if !s.Over {
		for _, cell := range blocks.Cells(s.Piece, s.Rotation) {
			board[s.Y+cell.Y][s.X+cell.X] = s.Piece + 1
		}
	}

	field := make([]string, 0, blocks.Height/rowsPerLine)
	for y := 0; y < blocks.Height; y += rowsPerLine {
		var row strings.Builder
		for x := range blocks.Width {
			row.WriteString(tiles[board[y][x]][board[y+rowsPerLine-1][x]])
		}
		field = append(field, row.String())
	}
	if s.Over {
		message := strings.Split(ansi.Wrap("Hope your prompts land better.", fieldWidth, " "), "\n")
		message = append([]string{"Game over"}, message...)
		start := (len(field) - len(message)) / 2
		banner := lg.NewStyle().Background(lg.Color("#FFAE59")).Foreground(lg.Color("#24180D")).
			Width(fieldWidth).Align(lg.Center)
		for i, line := range message {
			field[start+i] = banner.Bold(i == 0).Render(strings.TrimSpace(line))
		}
	}
	edge := lg.NewStyle().Foreground(t.muted)
	rule := strings.Repeat("─", fieldWidth)
	lines := []string{edge.Render("╭" + rule + "╮")}
	for _, row := range field {
		lines = append(lines, edge.Render("│")+row+edge.Render("│"))
	}
	lines = append(lines, edge.Render("╰"+rule+"╯"))

	var next [2][4]int
	cells := blocks.Cells(s.Next, 0)
	left, top := cells[0].X, cells[0].Y
	for _, cell := range cells {
		left, top = min(left, cell.X), min(top, cell.Y)
	}
	for _, cell := range cells {
		next[cell.Y-top][cell.X-left] = s.Next + 1
	}
	previewTiles := t.arcadeTiles(scale, t.background, s.Over)
	var preview []string
	for y := 0; y < len(next); y += rowsPerLine {
		var row strings.Builder
		for x := range next[y] {
			row.WriteString(previewTiles[next[y][x]][next[y+rowsPerLine-1][x]])
		}
		preview = append(preview, row.String())
	}

	state, action := "Playing", "p pause"
	if s.Over {
		state, action = "", "r restart"
	} else if s.Paused {
		state, action = "Paused", "p resume"
	}
	if wide {
		side := []string{"", edge.Bold(true).Render("NEXT"), preview[0]}
		side = append(side, preview[1:]...)
		side = append(side, "", edge.Bold(true).Render("SCORE"), t.highlight().Render(fmt.Sprint(s.Score)), "",
			fmt.Sprintf("Level %d", s.Level), fmt.Sprintf("Lines %d", s.Lines), t.highlight().Render(state))
		for i, line := range side {
			lines[i] += "   " + line
		}
	} else {
		for i, line := range lines {
			lines[i] = lg.PlaceHorizontal(w-4, lg.Center, line)
		}
		lines = append(lines, fmt.Sprintf("Score %d · Level %d", s.Score, s.Level),
			fmt.Sprintf("Lines %d", s.Lines), edge.Render("Next")+" "+preview[0]+" "+t.highlight().Render(state))
	}
	return t.dialog("Gomlin Blocks", strings.Join(lines, "\n"), "Esc back · "+action, m.helpHint(), w, h, false)
}

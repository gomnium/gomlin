package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/gomnium/gomlin/internal/blocks"
	"github.com/gomnium/gomlin/internal/protocol"
)

func TestArcadeDashboardFlow(t *testing.T) {
	m := New(t.Context(), nil, DefaultTheme())
	press := func(code rune) tea.Cmd {
		key := tea.KeyPressMsg{Code: code}
		if code >= 32 && code <= 126 {
			key.Text = string(code)
		}
		_, cmd := m.Update(key)
		return cmd
	}
	press('T')
	if strings.Contains(ansi.Strip(m.View().Content), "Gomlin Blocks") {
		t.Fatal("arcade opened during startup")
	}
	m.page = ""
	press('2')
	press('?')
	press('T')
	if strings.Contains(ansi.Strip(m.View().Content), "Gomlin Blocks") {
		t.Fatal("dashboard Help revealed the Easter egg")
	}
	press(tea.KeyEscape)
	press('t')
	if strings.Contains(ansi.Strip(m.View().Content), "Gomlin Blocks") {
		t.Fatal("lowercase t opened the arcade")
	}
	if press('T') == nil || !strings.Contains(ansi.Strip(m.View().Content), "Gomlin Blocks") {
		t.Fatal("T did not open the arcade and start gravity")
	}
	beforeHelp := m.arcade.game.State()
	pending := arcadeTick{m.arcade.generation}
	press('?')
	m.Update(pending)
	if m.arcade.game.State() != beforeHelp {
		t.Fatal("gravity continued behind Help")
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "Hard drop") {
		t.Fatal("arcade Help omitted gameplay controls")
	}
	press(tea.KeyEscape)
	press(tea.KeySpace)
	if m.arcade.game.State().Score == 0 {
		t.Fatal("hard drop failed to score")
	}
	m.Update(result{kind: "overview", value: protocol.Overview{Workers: 17}})
	press(tea.KeyEscape)
	view := ansi.Strip(m.View().Content)
	if m.tab != 1 || strings.Contains(view, "Gomlin Blocks") || !strings.Contains(view, "Workers 17") {
		t.Fatalf("closing the arcade did not restore the live dashboard: %q", view)
	}
	press(tea.KeyRight)
	if m.tab != 2 {
		t.Fatal("dashboard navigation did not resume")
	}
}

func TestArcadeGravityAndModalKeys(t *testing.T) {
	m := New(t.Context(), nil, DefaultTheme())
	m.page = ""
	press := func(key tea.KeyPressMsg) tea.Cmd {
		_, cmd := m.Update(key)
		return cmd
	}
	char := func(text string) tea.KeyPressMsg {
		return tea.KeyPressMsg{Code: rune(text[0]), Text: text}
	}
	press(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	if m.page != "" {
		t.Fatal("Ctrl+T opened the arcade")
	}
	press(char("T"))
	press(tea.KeyPressMsg{Code: tea.KeyLeft})
	if m.arcade.game.State().X != 2 || m.tab != 0 {
		t.Fatal("left did not move the piece exclusively")
	}

	first := arcadeTick{m.arcade.generation}
	_, next := m.Update(first)
	if next == nil || m.arcade.game.State().Y != 1 {
		t.Fatal("gravity did not advance and schedule another tick")
	}
	press(char("p"))
	press(char("p"))
	_, next = m.Update(first)
	if next != nil || m.arcade.game.State().Y != 1 {
		t.Fatal("a stale tick changed the resumed game")
	}

	m.Update(tea.WindowSizeMsg{Width: 25, Height: 18})
	if !m.arcade.game.State().Paused || !strings.Contains(ansi.Strip(m.View().Content), "Resize") {
		t.Fatal("undersized terminal did not pause the game and show a resize hint")
	}
	m.Update(tea.WindowSizeMsg{Width: arcadeMinWidth, Height: arcadeMinHeight})
	if !m.arcade.game.State().Paused || press(char("p")) == nil {
		t.Fatal("game did not stay paused until explicitly resumed after resize")
	}
	press(char("r"))
	if s := m.arcade.game.State(); s.Paused || s.Y != 0 || s.Score != 0 {
		t.Fatalf("restart did not reset the run: %+v", s)
	}

	press(char("3"))
	if m.page != "" || m.tab != 2 {
		t.Fatal("tab shortcut did not return to History")
	}
	if press(char("T")) != nil || !m.arcade.game.State().Paused {
		t.Fatal("reopening did not preserve the paused run")
	}
	if cmd := press(char("q")); cmd == nil {
		t.Fatal("quit did not return a command")
	} else if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("quit did not exit the dashboard")
	}

	m.page = "edit"
	press(char("T"))
	if m.page != "edit" || m.input.Value() != "T" {
		t.Fatal("the game hotkey interfered with planner typing")
	}
}

func TestArcadeSquareUsesBalancedProportions(t *testing.T) {
	m := New(t.Context(), nil, DefaultTheme())
	m.arcade.game = blocks.New(func() int { return 1 })
	for _, size := range []struct {
		height, rows, columns int
		tile                  string
	}{
		{arcadeMinHeight, 1, 2, "█"},
		{arcadeTallHeight, 2, 4, "▔"},
	} {
		m.h = size.height
		lines := strings.Split(ansi.Strip(m.arcadeView()), "\n")
		if len(lines) != size.height || !strings.Contains(strings.Join(lines, "\n"), "Playing") {
			t.Fatalf("arcade at height %d clipped its dialog: %q", size.height, lines)
		}
		for row := range size.rows {
			if got := strings.Count(strings.Split(lines[2+row], "│")[2], size.tile); got != size.columns {
				t.Fatalf("height %d: square row %d has %d columns, want %d", size.height, row, got, size.columns)
			}
		}
		if strings.Contains(strings.Split(lines[2+size.rows], "│")[2], size.tile) {
			t.Fatal("square extended into an extra terminal row")
		}
	}
}

func TestArcadeGameOverIsInsideBoard(t *testing.T) {
	m := New(t.Context(), nil, DefaultTheme())
	m.arcade.game = blocks.New(func() int { return 1 })
	for !m.arcade.game.State().Over {
		m.arcade.game.Input("space")
	}
	for _, size := range [][2]int{{26, 19}, {100, 36}} {
		m.w, m.h = size[0], size[1]
		view := m.arcadeView()
		for _, line := range strings.Split(view, "\n") {
			if strings.Contains(line, "Game over") || strings.Contains(line, "prompts") {
				if !strings.Contains(line, "48;2;255;174;89") {
					t.Fatalf("game-over banner at %v lacks its orange background: %q", size, line)
				}
			}
		}
		plain := ansi.Strip(view)
		for _, line := range strings.Split(plain, "\n") {
			if strings.Contains(line, "Game over") {
				if strings.Count(line[:strings.Index(line, "Game over")], "│") != 2 {
					t.Fatalf("game-over title fell outside the board at %v: %q", size, line)
				}
			}
		}
		if strings.Count(plain, "Game over") != 1 || !strings.Contains(plain, "prompts") || !strings.Contains(plain, "better.") {
			t.Fatalf("game-over overlay missing at %v: %q", size, plain)
		}
	}
}

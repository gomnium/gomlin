package tui

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"

	lg "charm.land/lipgloss/v2"
)

func TestNativeClientSettingsOverrideLegacySettings(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("AppData", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	base, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	write := func(path, server string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(`{"server":"`+server+`"}`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(dir, "gomlin-v2", "client.json"), "https://legacy.example")
	write(filepath.Join(base, "gomlin", "client.json"), "https://current.example")
	cfg, err := LoadClientConfig("")
	if err != nil || cfg.Connection.Server != "https://current.example" {
		t.Fatalf("native client config: %+v, %v", cfg.Connection, err)
	}
}

func TestClientConfigIgnoresLegacyLayout(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("AppData", dir)
	cfg, err := LoadClientConfig("")
	stock := cfg.Theme
	if err != nil || stock != DefaultTheme() {
		t.Fatalf("client without config: %v", err)
	}
	path := filepath.Join(dir, "gomlin-v2", "client.json")
	if err := os.Mkdir(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, legacy := range []string{`"classic"`, `"modern"`, `"other"`, `{"obsolete":true}`} {
		write(`{"layout":` + legacy + `,"server":"https://gomlin.example","token_file":"/tmp/operator","theme":{
			"background":"#EFEFEF","primary":"#111122","accent":"#335588","muted":"#556677",
			"footer_background":"#112244","footer_text":"#CCDDEE","backdrop":"#778899",
			"success":"#117711","warning":"#BB7700","error":"#BB1111"
		}}`)
		cfg, err := LoadClientConfig("")
		if err != nil {
			t.Fatalf("legacy layout %s: %v", legacy, err)
		}
		if cfg.Connection.Server != "https://gomlin.example" || cfg.Connection.TokenFile != "/tmp/operator" {
			t.Fatalf("legacy layout %s changed connection settings: %+v", legacy, cfg.Connection)
		}
		want := Theme{
			background: lg.Color("#EFEFEF"), primary: lg.Color("#111122"),
			accent: lg.Color("#335588"), muted: lg.Color("#556677"),
			footerBackground: lg.Color("#112244"), footerText: lg.Color("#CCDDEE"),
			backdrop: lg.Color("#778899"), success: lg.Color("#117711"),
			warning: lg.Color("#BB7700"), failure: lg.Color("#BB1111"),
		}
		if cfg.Theme != want {
			t.Fatalf("legacy layout %s changed theme settings: %+v", legacy, cfg.Theme)
		}
	}
	for _, invalid := range []string{`{"theme":{"accent":"not-a-color"}}`, `{"theme":{"typo":"#111111"}}`, `{"layout":`, `{"token-file":"/tmp/operator"}`} {
		write(invalid)
		if _, err := LoadClientConfig(path); err == nil {
			t.Fatalf("accepted %s", invalid)
		}
	}
	if _, err := LoadClientConfig(path + ".missing"); err == nil {
		t.Fatal("ignored missing explicit config")
	}
}

func TestNestedDialogDimsOnlyBehindActiveFrame(t *testing.T) {
	th := DefaultTheme()
	th.background, th.primary = lg.Color("#FBFAF8"), lg.Color("#28292A")
	th.footerBackground, th.footerText = lg.Color("#4559AB"), lg.Color("#FEFEFC")
	th.backdrop = lg.Color("#787878")
	const w, h = 44, 14
	wide := th.dialog("Draft", "Draft text", "draft keys", "", 36, 10, false)
	help := th.dialog("Help", "Keys", "close", "", 18, 6, false)
	base := strings.Repeat("Dashboard\n", h-1) + th.band("dashboard keys", w, false)
	type point struct {
		x, y   int
		fg, bg color.Color
	}
	check := func(boxes []string, points ...point) {
		t.Helper()
		c := lg.NewCanvas(w, h).Compose(lg.NewLayer(th.screen(base, boxes, image.Rectangle{}, w, h)))
		for _, p := range points {
			s := c.CellAt(p.x, p.y).Style
			if s.Fg == nil || s.Bg == nil || color.NRGBAModel.Convert(s.Fg) != color.NRGBAModel.Convert(p.fg) || color.NRGBAModel.Convert(s.Bg) != color.NRGBAModel.Convert(p.bg) {
				t.Fatalf("cell (%d,%d) = %v, want %v on %v", p.x, p.y, s, p.fg, p.bg)
			}
		}
	}
	check(nil, point{0, 0, th.primary, th.background}, point{1, 13, th.footerText, th.footerBackground})
	check([]string{wide}, point{0, 0, th.backdrop, th.background}, point{1, 13, th.backdrop, th.background}, point{6, 11, th.footerText, th.footerBackground})
	check([]string{wide, help}, point{6, 11, th.backdrop, th.background}, point{13, 4, th.accent, th.background}, point{16, 9, th.footerText, th.footerBackground})
}

func TestDialogFooterColorsReachBothBorderCenters(t *testing.T) {
	th := DefaultTheme()
	th.background = lg.Color("#243040")
	th.footerBackground = lg.Color("#4874BE")
	for _, tc := range []struct {
		footer  string
		w, h    int
		warning bool
	}{
		{"Esc / ? close", 61, 12, false},
		{"● ACP connected\nCtrl+S send · Ctrl+D draft", 82, 24, false},
		{"Planner offline\nEsc close", 35, 10, true},
		{"Status\nEsc close", 16, 2, true},
	} {
		box := th.dialog("Ticket", "Content", tc.footer, "", tc.w, tc.h, tc.warning)
		c := lg.NewCanvas(tc.w, tc.h).Compose(lg.NewLayer(th.screen("", []string{box}, image.Rectangle{}, tc.w, tc.h)))
		rows := min(tc.h-1, 1+strings.Count(tc.footer, "\n"))
		band := color.NRGBAModel.Convert(th.bandColor(tc.warning))
		for y := tc.h - rows; y < tc.h; y++ {
			for x := range tc.w {
				cell := c.CellAt(x, y)
				if x == 0 || x == tc.w-1 {
					want := "▐"
					if x > 0 {
						want = "▌"
					}
					if cell.Content != want || cell.Style.Fg == nil || color.NRGBAModel.Convert(cell.Style.Fg) != band ||
						cell.Style.Bg == nil || color.NRGBAModel.Convert(cell.Style.Bg) != color.NRGBAModel.Convert(th.background) {
						t.Fatalf("footer edge (%d,%d): %+v", x, y, cell)
					}
				} else if cell.Style.Bg == nil || color.NRGBAModel.Convert(cell.Style.Bg) != band {
					t.Fatalf("gap in footer at (%d,%d)", x, y)
				}
			}
		}
	}
}

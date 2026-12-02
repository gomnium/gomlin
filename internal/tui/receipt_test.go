package tui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/gomnium/gomlin/internal/client"
)

func TestTicketSaveReceipt(t *testing.T) {
	const target = "https://example.org/group/project/-/work_items/79?view=%2F"
	for _, tc := range []struct {
		name, action, url, label string
		issue                    int
		key                      rune
	}{
		{"queued", "queue", target, "Open issue #79 ↗", 79, 'p'},
		{"IPv4 host", "queue", "http://192.0.2.79:8080/-/work_items/79", "Open issue #79 ↗", 79, 'p'},
		{"IPv6 host with embedded IPv4", "queue", "https://[::ffff:192.0.2.79]/-/work_items/79", "Open issue #79 ↗", 79, 'p'},
		{"invalid IPv6 host", "draft", "https://[::ffff:256.256.256.256]/-/work_items/79", "", 79, 'd'},
		{"draft without number", "draft", target, "Open issue", 0, 'd'},
		{"missing", "draft", "", "", 79, 'd'},
		{"malformed", "draft", "https:///work_items/79", "", 79, 'd'},
		{"IPv4 octets out of range", "draft", "https://256.256.256.256/-/work_items/79", "", 79, 'd'},
		{"mixed IPv4 octets out of range", "draft", "https://256.256.256.0xff/-/work_items/79", "", 79, 'd'},
		{"short IPv4 host", "queue", "https://127.1/-/work_items/79", "Open issue #79 ↗", 79, 'p'},
		{"mixed IPv4 host", "queue", "https://127.00.0x1/-/work_items/79", "Open issue #79 ↗", 79, 'p'},
		{"unmatched host bracket", "draft", "https://example.org]/-/work_items/79", "", 79, 'd'},
		{"malformed query escape", "draft", "https://example.org/group/project/-/work_items/79?view=%ZZ", "", 79, 'd'},
		{"port out of range", "draft", "https://example.org:99999/-/work_items/79", "", 79, 'd'},
		{"wrong scheme", "draft", "ftp://example.org/work_items/79", "", 79, 'd'},
		{"control character", "draft", target + "\x07", "", 79, 'd'},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("POST /v1/sessions/sample/save", func(w http.ResponseWriter, r *http.Request) {
				var request struct {
					Action string `json:"action"`
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Errorf("decode save request: %v", err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if request.Action != tc.action {
					t.Errorf("Ctrl+%c posted action %q, want %q", tc.key, request.Action, tc.action)
				}
				_ = json.NewEncoder(w).Encode(struct {
					URL   string `json:"url"`
					Issue int    `json:"issue,omitempty"`
				}{tc.url, tc.issue})
			})
			srv := httptest.NewServer(mux)
			defer srv.Close()
			c, err := client.New(srv.URL, "fixture")
			if err != nil {
				t.Fatal(err)
			}
			m := New(t.Context(), c, DefaultTheme())
			m.page = "preview"
			m.session.ID = "sample"
			_, save := m.Update(tea.KeyPressMsg{Code: tc.key, Mod: tea.ModCtrl})
			if save == nil {
				t.Fatalf("Ctrl+%c did not start a save", tc.key)
			}
			m.Update(save())
			toggle := tea.KeyPressMsg{Code: 'U', Text: "U"}
			view := m.View().Content
			plain := ansi.Strip(view)
			if !strings.Contains(plain, "Saved") {
				t.Fatalf("missing confirmation: %q", plain)
			}
			if tc.label == "" {
				if strings.Contains(view, "\x1b]8;") || strings.Contains(plain, "Open issue") || strings.Contains(plain, "Show URL") {
					t.Errorf("unusable URL generated initial link or action: %q", plain)
				}
				m.Update(toggle)
				view = m.View().Content
				if strings.Contains(view, "\x1b]8;") || strings.Contains(view, "Open issue") || strings.Contains(view, "Show URL") || strings.Contains(view, "Hide URL") || (tc.url != "" && strings.Contains(ansi.Strip(view), strings.TrimSuffix(tc.url, "\x07"))) {
					t.Fatalf("unusable URL generated link or action: %q", ansi.Strip(view))
				}
				return
			}
			target := tc.url
			if !strings.Contains(view, "\x1b]8;;"+target+"\x07") || !strings.Contains(plain, tc.label) || (tc.issue == 0 && strings.Contains(plain, "Open issue ↗")) || strings.Contains(plain, target) || !strings.Contains(plain, "U Show URL") {
				t.Fatalf("incorrect initial receipt: %q", plain)
			}
			m.Update(toggle)
			plain = ansi.Strip(m.View().Content)
			if !strings.Contains(plain, target) || !strings.Contains(plain, "U Hide URL") {
				t.Fatalf("URL was not revealed: %q", plain)
			}
			m.Update(toggle)
			plain = ansi.Strip(m.View().Content)
			if strings.Contains(plain, target) || !strings.Contains(plain, "U Show URL") {
				t.Fatalf("URL was not hidden again: %q", plain)
			}
			m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
			if m.page == "receipt" {
				t.Fatal("Esc did not close the receipt")
			}
		})
	}
}

func TestTicketSaveReceiptCopiesLongURL(t *testing.T) {
	const tail = "end-of-issue-url"
	target := "https://example.org/-/work_items/79?ref=" + strings.Repeat("abcdefghij", 25) + tail
	m := New(t.Context(), nil, DefaultTheme())
	m.Update(tea.WindowSizeMsg{Width: 42, Height: 9})
	m.page = "receipt"
	m.receipt.URL = target
	toggle := tea.KeyPressMsg{Code: 'U', Text: "U"}
	copyKey := tea.KeyPressMsg{Code: 'C', Text: "C"}
	_, cmd := m.Update(copyKey)
	if cmd != nil {
		t.Fatal("copy is available before revealing the URL")
	}
	m.Update(toggle)
	_, cmd = m.Update(copyKey)
	if cmd == nil {
		t.Fatal("C did not copy the revealed URL")
	}
	if got, want := cmd(), tea.SetClipboard(target)(); !reflect.DeepEqual(got, want) {
		t.Fatalf("clipboard message = %q, want exact URL %q", got, want)
	}
	view := func() string { return ansi.Strip(m.View().Content) }
	if !strings.Contains(view(), "C Copy") || !strings.Contains(view(), "https://") || strings.Contains(view(), tail) {
		t.Fatalf("expected the start of the URL in the small dialog: %q", view())
	}
	for range len(target) {
		if strings.Contains(view(), tail) {
			break
		}
		m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	}
	if !strings.Contains(view(), tail) {
		t.Fatalf("could not scroll to the end of the URL: %q", view())
	}
	for range len(target) {
		if strings.Contains(view(), "https://") {
			break
		}
		m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	}
	if !strings.Contains(view(), "https://") {
		t.Fatalf("could not scroll back to the start: %q", view())
	}
	m.Update(toggle)
	if strings.Contains(view(), "https://") || !strings.Contains(view(), "U Show URL") {
		t.Fatalf("URL still visible after hiding: %q", view())
	}
}

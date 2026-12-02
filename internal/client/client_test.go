package client

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientKeepsTokenOnConfiguredOriginAndExplainsFailures(t *testing.T) {
	visited := false
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { visited = true }))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer operator" {
			t.Error("missing operator credential")
		}
		switch r.URL.Path {
		case "/v1/redirect":
			http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
		case "/v1/rejected":
			w.WriteHeader(409)
			fmt.Fprint(w, `{"error":"reopen the issue"}`)
		default:
			fmt.Fprint(w, "invalid JSON")
		}
	}))
	defer srv.Close()
	c, err := New(srv.URL+"/", "operator")
	if err != nil {
		t.Fatal(err)
	}
	for path, msg := range map[string]string{"redirect": "307", "rejected": "reopen the issue", "malformed": "invalid"} {
		var out map[string]any
		if err := c.JSON(t.Context(), "GET", path, nil, &out); err == nil || !strings.Contains(err.Error(), msg) {
			t.Errorf("%s: %v", path, err)
		}
	}
	if visited {
		t.Fatal("followed redirect away from configured server")
	}
	for _, base := range []string{"http://example.org", "https://user@host", "https://host/?token=x", "/relative"} {
		if _, err := New(base, "operator"); err == nil {
			t.Errorf("accepted %s", base)
		}
	}
}

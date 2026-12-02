package main

import (
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClientStartup(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("AppData", dir)
	token := filepath.Join(dir, "token")
	if err := os.WriteFile(token, []byte("operator"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"GOMLIN_URL", "GOMLIN_TOKEN_FILE", "GOMLIN_CLIENT_CONFIG"} {
		t.Setenv(k, "")
	}
	t.Setenv("GOMLIN_LAYOUT", "obsolete")
	for _, tc := range []struct {
		name string
		args []string
		msg  string
		want error
	}{
		{"version", []string{"version"}, "", nil},
		{"missing connection", nil, "GOMLIN_URL", nil},
		{"missing token", []string{"--server", "https://example.invalid", "--token-file", token + "-absent"}, "", os.ErrNotExist},
		{"insecure remote", []string{"--server", "http://example.invalid", "--token-file", token}, "HTTPS", nil},
		{"removed layout flag", []string{"--server", "http://127.0.0.1", "--token-file", token, "--layout", "classic"}, "flag provided but not defined: -layout", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prev, args := flag.CommandLine, os.Args
			t.Cleanup(func() { flag.CommandLine = prev; os.Args = args })
			flag.CommandLine = flag.NewFlagSet("gomlin", flag.ContinueOnError)
			os.Args = append([]string{"gomlin"}, tc.args...)
			err := run()
			if tc.want != nil {
				if !errors.Is(err, tc.want) {
					t.Fatalf("run: %v; want %v", err, tc.want)
				}
				return
			}
			if (err == nil) != (tc.msg == "") || err != nil && !strings.Contains(err.Error(), tc.msg) {
				t.Fatalf("run: %v", err)
			}
		})
	}
}

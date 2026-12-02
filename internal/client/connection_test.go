package client

import (
	"encoding/json"
	"os"
	"path/filepath"

	"testing"
)

func TestLocalConnection(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("AppData", dir)
	base, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(base, "gomlin", "server.json")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	token := filepath.Join(dir, "operator")
	write := func(listen string) {
		b, err := json.Marshal(map[string]any{"listen": listen, "api_token_file": token, "gitlab": map[string]string{"token_file": "forge-secret"}})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ResolveConnection(); err == nil {
		t.Fatal("missing configuration accepted")
	}
	write("[::1]:8432")
	local := Connection{"http://[::1]:8432", token}
	remote := Connection{"https://server.example", "remote-token"}
	for _, tc := range []struct {
		settings []Connection
		want     Connection
		fails    bool
	}{
		{nil, local, false},
		{[]Connection{{Server: local.Server + "/"}}, local, false},
		{[]Connection{remote}, remote, false},
		{[]Connection{{Server: remote.Server}, {Server: local.Server, TokenFile: token}}, Connection{}, true},
		{[]Connection{{Server: "http://[::1]:1234"}}, Connection{}, true},
		{[]Connection{{Server: remote.Server}, remote}, remote, false},
		{[]Connection{{TokenFile: "override"}, remote}, Connection{remote.Server, "override"}, false},
	} {
		got, err := ResolveConnection(tc.settings...)
		if (err != nil) != tc.fails || got != tc.want {
			t.Errorf("%v: got %+v, %v; want %+v", tc.settings, got, err, tc.want)
		}
	}
	legacy := filepath.Join(base, "gomlin-v2", "server.json")
	if err := os.Mkdir(filepath.Dir(legacy), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, legacy); err != nil {
		t.Fatal(err)
	}
	if got, err := ResolveConnection(); err != nil || got != local {
		t.Fatal(got, err)
	}
	for _, address := range []string{"0.0.0.0:8432", "localhost:0", "invalid"} {
		write(address)
		if _, err := ResolveConnection(); err == nil {
			t.Errorf("accepted %q", address)
		}
		if got, err := ResolveConnection(remote); err != nil || got != remote {
			t.Fatal(got, err)
		}
	}
}

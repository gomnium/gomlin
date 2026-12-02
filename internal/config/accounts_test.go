package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadNamedAccountsWithoutLegacy(t *testing.T) {
	raw, err := os.ReadFile("../../examples/server.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err = json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	delete(doc, "gitlab")
	doc["accounts"] = map[string]any{"public": map[string]string{"provider": "github", "group": "Gomnium", "token_file": "/secrets/public"}}
	path := filepath.Join(t.TempDir(), "server.json")
	raw, _ = json.Marshal(doc)
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	_, err = Load(path)
	if err != nil {
		t.Fatal(err)
	}
}

func TestAccountBoundaries(t *testing.T) {
	base := Account{Provider: "gitlab", URL: "https://gitlab.example", Group: "org", TokenFile: "/tokens/bot"}
	for _, change := range []func(*Account){
		func(a *Account) { a.Group = "org/sub" },
		func(a *Account) { a.URL = "https://name:secret@gitlab.example" },
		func(a *Account) { a.TokenFile = "relative" },
		func(a *Account) { a.Group = "../other" },
		func(a *Account) { a.Provider = "unknown" },
	} {
		other := base
		change(&other)
		cfg := Config{Accounts: map[string]Account{"primary": base, "secondary": other}}
		if cfg.checkAccounts() == nil {
			t.Fatal("invalid configuration accepted")
		}
	}
	cfg := Config{Accounts: map[string]Account{"a": base, "b": {Provider: "gitlab", URL: base.URL, Group: "organization", TokenFile: "/tokens/b"}}}
	if err := cfg.checkAccounts(); err != nil {
		t.Fatal(err)
	}
}

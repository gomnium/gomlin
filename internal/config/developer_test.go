package config

import "testing"

func TestDeveloperAccessValidatesPrivateGitMirrors(t *testing.T) {
	c := Config{Profiles: map[string]Profile{"codex": {Provider: "openai"}}}
	c.GitLab.Group = "gomnium"
	good := GitMirror{Source: "https://github.com/gomnium/gomnium", Project: "gomnium/gomnium"}
	c.DeveloperAccess = map[string]DeveloperAccess{"codex": {Network: true, GitMirrors: []GitMirror{good}}}
	if err := c.checkDeveloperAccess(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []GitMirror{
		{Source: good.Source, Project: "other/private"},
		{Source: good.Source, Project: "gomnium/../other/private"},
		{Source: "https://a:b@github.com/gomnium/gomnium", Project: good.Project},
		{Source: "https://github.com/gomnium/gomnium?extra=yes", Project: good.Project},
	} {
		c.DeveloperAccess["codex"] = DeveloperAccess{Network: true, GitMirrors: []GitMirror{bad}}
		if c.checkDeveloperAccess() == nil {
			t.Fatalf("accepted invalid mirror %+v", bad)
		}
	}
}

func TestDeveloperNetworkIsOptional(t *testing.T) {
	c := Config{Profiles: map[string]Profile{"dev": {Provider: "openai"}}}
	for _, access := range []DeveloperAccess{{}, {Network: true}, {Network: true, ReadIssues: true}} {
		c.DeveloperAccess = map[string]DeveloperAccess{"dev": access}
		if err := c.checkDeveloperAccess(); err != nil {
			t.Fatal(err)
		}
	}
	c.DeveloperAccess["dev"] = DeveloperAccess{ReadIssues: true}
	if err := c.checkDeveloperAccess(); err == nil {
		t.Fatal("private reads need network access")
	}
}

func TestDeveloperMirrorsBelongToTheirAccount(t *testing.T) {
	cfg := Config{Profiles: map[string]Profile{"codex": {Provider: "openai"}}, Accounts: map[string]Account{"external": {Provider: "github", Group: "org"}}}
	mirror := GitMirror{Account: "external", Source: "https://github.com/org/module", Project: "org/module"}
	cfg.DeveloperAccess = map[string]DeveloperAccess{"codex": {Network: true, GitMirrors: []GitMirror{mirror}}}
	if err := cfg.checkDeveloperAccess(); err != nil {
		t.Fatal(err)
	}
	mirror.Account = "missing"
	cfg.DeveloperAccess["codex"] = DeveloperAccess{Network: true, GitMirrors: []GitMirror{mirror}}
	if cfg.checkDeveloperAccess() == nil {
		t.Fatal("accepted mirror without its owning account")
	}
}

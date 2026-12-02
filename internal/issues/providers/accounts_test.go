package providers

import (
	"context"
	"errors"
	"testing"

	"github.com/gomnium/gomlin/internal/config"
	"github.com/gomnium/gomlin/internal/issues"
)

type fixtureForge struct {
	issues.Provider
	native   int64
	comments []string
}

func (f *fixtureForge) Check(context.Context) error { return nil }
func (f *fixtureForge) Projects(context.Context, config.Config) ([]issues.Project, error) {
	return []issues.Project{{ID: f.native, Name: "org/repo"}}, nil
}
func (f *fixtureForge) Comment(_ context.Context, pid, id int64, body string) (int64, error) {
	if pid != f.native || id != 7 {
		return 0, errors.New("wrong provider identity")
	}
	f.comments = append(f.comments, body)
	return 1, nil
}
func TestRouterSeparatesInstancesAndKeepsIDsAcrossRestarts(t *testing.T) {
	dir := t.TempDir()
	accounts := map[string]config.Account{"": {Provider: "gitlab", URL: "https://lab"}, "public": {Provider: "github", URL: "https://github.com"}, "second": {Provider: "github", URL: "https://github.com"}}
	slots, err := instanceSlots(dir, accounts)
	if err != nil {
		t.Fatal(err)
	}
	if slots[""] != 0 || slots["public"] == 0 || slots["second"] != slots["public"] {
		t.Fatal(slots)
	}
	a, b := &fixtureForge{native: 42}, &fixtureForge{native: 42}
	router := Router{connections: []connection{
		{"", slots[""], func() (issues.Provider, error) { return a, nil }},
		{"public", slots["public"], func() (issues.Provider, error) { return b, nil }},
		{"unavailable", 2, func() (issues.Provider, error) { return nil, errors.New("offline") }},
	}}
	projects, err := router.Projects(t.Context(), config.Config{})
	var partial *issues.PartialDiscovery
	if !errors.As(err, &partial) || len(projects) != 2 || projects[0].ID != 42 || projects[1].ID == 42 {
		t.Fatalf("%+v %v", projects, err)
	}
	for _, p := range projects {
		if _, err = router.Comment(t.Context(), p.ID, 7, p.Account+" message"); err != nil {
			t.Fatal(err)
		}
	}
	if len(a.comments) != 1 || a.comments[0] != " message" || len(b.comments) != 1 || b.comments[0] != "public message" {
		t.Fatal(a.comments, b.comments)
	}
	if _, err = router.Comment(t.Context(), 99, 7, "unknown"); err == nil {
		t.Fatal("routed unknown project")
	}
	delete(accounts, "public")
	accounts["renamed"] = accounts["second"]
	accounts["another"] = config.Account{Provider: "gitlab", URL: "https://other"}
	after, err := instanceSlots(dir, accounts)
	if err != nil || after["renamed"] != slots["public"] || after["another"] == slots["public"] {
		t.Fatal(after, err)
	}
}

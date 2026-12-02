package main

import (
	tea "charm.land/bubbletea/v2"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/gomnium/gomlin/internal/buildinfo"
	"github.com/gomnium/gomlin/internal/client"
	"github.com/gomnium/gomlin/internal/tui"
	"net/url"
	"os"
	"strconv"
	"strings"
)

func main() {
	if e := run(); e != nil {
		fmt.Fprintln(os.Stderr, "gomlin:", e)
		os.Exit(1)
	}
}
func run() error {
	server := flag.String("server", "", "Gomlin API URL")
	file := flag.String("token-file", "", "operator token file")
	configFile := flag.String("config", os.Getenv("GOMLIN_CLIENT_CONFIG"), "TUI client config file")
	v := flag.Bool("version", false, "print build identity")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "Usage: gomlin [connection flags] [skills | worker run|status TASK [-project ID] [-input TEXT]]")
		flag.PrintDefaults()
	}
	if err := flag.CommandLine.Parse(os.Args[1:]); err != nil {
		return err
	}
	if *v || (flag.NArg() == 1 && flag.Arg(0) == "version") {
		fmt.Println("Gomlin", buildinfo.Current())
		return nil
	}
	cfg, e := tui.LoadClientConfig(*configFile)
	if e != nil {
		return e
	}
	connection, e := client.ResolveConnection(
		client.Connection{Server: *server, TokenFile: *file},
		client.Connection{Server: os.Getenv("GOMLIN_URL"), TokenFile: os.Getenv("GOMLIN_TOKEN_FILE")},
		cfg.Connection,
	)
	if e != nil {
		return e
	}
	b, e := os.ReadFile(connection.TokenFile)
	if e != nil {
		return e
	}
	c, e := client.New(connection.Server, strings.TrimSpace(string(b)))
	if e != nil {
		return e
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	if flag.NArg() > 0 {
		args := flag.Args()
		var result any
		if len(args) == 1 && args[0] == "skills" {
			var names []string
			if err := c.JSON(ctx, "GET", "skills", nil, &names); err != nil {
				return err
			}
			for _, name := range names {
				fmt.Println(name)
			}
			return nil
		}
		if len(args) < 3 || args[0] != "worker" || (args[1] != "run" && args[1] != "status") {
			return errors.New("use gomlin --help for commands")
		}
		fs := flag.NewFlagSet("worker", flag.ContinueOnError)
		project := fs.Int64("project", 0, "enrolled project ID for role overrides")
		input := fs.String("input", "", "operator instructions for this run")
		if err := fs.Parse(args[3:]); err != nil {
			return err
		}
		if fs.NArg() != 0 || *project < 0 || strings.ContainsAny(args[2], "/?#") || args[2] == "" {
			return errors.New("invalid worker arguments")
		}
		path := "workers/" + url.PathEscape(args[2])
		if args[1] == "run" {
			e = c.JSON(ctx, "POST", path, map[string]any{"project": *project, "input": *input}, &result)
		} else {
			e = c.JSON(ctx, "GET", path+"?project="+strconv.FormatInt(*project, 10), nil, &result)
		}
		if e != nil {
			return e
		}
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(result)
	}
	dashboard := tui.New(ctx, c, cfg.Theme)
	defer dashboard.Close()
	_, e = tea.NewProgram(dashboard).Run()
	return e
}

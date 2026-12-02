package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"github.com/charmbracelet/x/term"
	"github.com/gomnium/gomlin/internal/agent"
	"github.com/gomnium/gomlin/internal/api"
	"github.com/gomnium/gomlin/internal/buildinfo"
	"github.com/gomnium/gomlin/internal/client"
	"github.com/gomnium/gomlin/internal/config"
	"github.com/gomnium/gomlin/internal/engine"
	"github.com/gomnium/gomlin/internal/filelock"
	"github.com/gomnium/gomlin/internal/issues/providers"
	"github.com/gomnium/gomlin/internal/model"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "gomlin-server:", err)
		os.Exit(1)
	}
}
func run() error {
	path := flag.String("config", "", "server configuration file")
	detach := flag.Bool("d", false, "start detached")
	serve := flag.Bool("foreground", false, "run as a foreground service")
	check := flag.Bool("check-config", false, "validate central configuration and exit")
	checkSkills := flag.Bool("check-skills", false, "fetch server skill sources, validate role bindings, and list skill IDs")
	version := flag.Bool("version", false, "print build identity")
	flag.Parse()
	if *version || (flag.NArg() == 1 && flag.Arg(0) == "version") {
		fmt.Println("Gomlin server", buildinfo.Current())
		return nil
	}
	if *path == "" {
		dir, e := os.UserConfigDir()
		if e != nil {
			return e
		}
		*path = filepath.Join(dir, "gomlin", "server.json")
	}
	cfg, err := config.Load(*path)
	if err != nil {
		return err
	}
	if *checkSkills {
		ctx := context.Background()
		legacy, err := agent.ReadSkills(ctx, cfg)
		if err != nil {
			return err
		}
		dir, err := os.MkdirTemp("", "gomlin-check-skills-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		cfg.StateDir = dir
		var catalog agent.Catalog
		all, err := catalog.Discover(ctx, cfg, legacy)
		if err != nil {
			return err
		}
		for name := range cfg.Policy.SkillNames() {
			if _, ok := all[name]; !ok {
				return fmt.Errorf("missing configured skill %q", name)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(all)) {
			fmt.Println(name)
		}
		return nil
	}
	if *check {
		fmt.Println("Configuration valid")
		return nil
	}
	token, err := config.Secret(cfg.APITokenFile)
	if err != nil {
		return err
	}
	if len(token) < 32 {
		return errors.New("API token must be at least 32 characters")
	}
	if *serve || (!*detach && !term.IsTerminal(os.Stdin.Fd())) {
		return service(cfg, token, *path)
	}
	address := "http://" + cfg.Listen
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if probeStatus(address, token) != nil {
		child := exec.Command(exe, "--config", *path, "--foreground")
		listen, err := startDetached(child, cfg.StateDir, token)
		if err != nil {
			return err
		}
		if err := child.Process.Release(); err != nil {
			return err
		}
		address = "http://" + listen
	}
	if *detach {
		fmt.Println("Gomlin server ready at", address)
		return nil
	}
	bin, err := exec.LookPath(filepath.Join(filepath.Dir(exe), "gomlin"))
	if err != nil {
		bin, err = exec.LookPath("gomlin")
		if err != nil {
			return fmt.Errorf("server ready at %s; install the gomlin client to open its dashboard", address)
		}
	}
	cmd := exec.Command(bin, "--server", address, "--token-file", cfg.APITokenFile)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func probeStatus(address, token string) error {
	apiClient, err := client.New(address, token)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var info buildinfo.Info
	if err := apiClient.JSON(ctx, "GET", "status", nil, &info); err != nil {
		return err
	}
	if info.Version == "" {
		return errors.New("status response has no server version")
	}
	return nil
}

const startupEnv = "GOMLIN_STARTUP_FD"

func startupPipe() (*os.File, error) {
	value, ok := os.LookupEnv(startupEnv)
	if !ok {
		return nil, nil
	}
	os.Unsetenv(startupEnv)
	return inheritedPipe(value)
}

// startDetached reaps a failed child. The caller owns the ready process.
func startDetached(cmd *exec.Cmd, stateDir, token string) (string, error) {
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		return "", err
	}
	r, w, err := os.Pipe()
	if err != nil {
		return "", err
	}
	defer r.Close()
	defer w.Close()
	log, err := os.OpenFile(filepath.Join(stateDir, "server.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	defer log.Close()
	if err := configureDetached(cmd, w); err != nil {
		return "", err
	}
	cmd.Stdout = log
	cmd.Stderr = log
	if err = cmd.Start(); err != nil {
		return "", err
	}
	w.Close()
	data, err := io.ReadAll(r)
	status := strings.TrimSpace(string(data))
	if addr, ready := strings.CutPrefix(status, "READY "); err == nil && ready {
		if err := probeStatus("http://"+addr, token); err != nil {
			if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
				_ = cmd.Process.Kill()
			}
			kill := time.AfterFunc(10*time.Second, func() { _ = cmd.Process.Kill() })
			_ = cmd.Wait()
			kill.Stop()
			return "", fmt.Errorf("server at %s failed its startup check: %w (see %s)", addr, err, log.Name())
		}
		return addr, nil
	}
	_ = cmd.Wait()
	if reason, ok := strings.CutPrefix(status, "ERROR "); ok {
		return "", errors.New(reason)
	}
	return "", fmt.Errorf("server exited before reporting readiness; see %s", log.Name())
}
func service(cfg config.Config, token, path string) (failure error) {
	notify, err := startupPipe()
	if err != nil {
		return err
	}
	if notify != nil {
		defer func() {
			if notify != nil {
				if failure != nil {
					fmt.Fprintln(notify, "ERROR", failure)
				}
				notify.Close()
			}
		}()
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := os.MkdirAll(cfg.StateDir, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(cfg.StateDir, "server.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if filelock.Try(lock) != nil {
		return errors.New("another server owns this state directory")
	}
	provider, err := providers.New(cfg)
	if err != nil {
		return err
	}
	db, err := model.Open(ctx, cfg.StateDir)
	if err != nil {
		return err
	}
	defer db.Close()
	run, err := engine.New(ctx, cfg, provider, db)
	if err != nil {
		return err
	}
	plan := engine.NewPlanner(run)
	defer plan.Stop()
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: api.New(run, plan, token), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: time.Minute}
	exited := make(chan error, 1)
	go func() { exited <- srv.Serve(ln) }()
	run.Start()
	if notify != nil {
		fmt.Fprintln(notify, "READY", ln.Addr())
		notify.Close()
		notify = nil
	}
	fmt.Println("Gomlin server", buildinfo.Current(), "ready at", ln.Addr())
	select {
	case <-ctx.Done():
	case err = <-exited:
		stop()
	}
	drain, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if e := srv.Shutdown(drain); e != nil {
		srv.Close()
	}
	run.Wait()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

package acp

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const codexBinary = "codex.exe"
const launcherName = "gomlin-codex-launcher.exe"

// The ACP adapter accepts a path to an executable. A hard link to this
// executable forwards argv and stdio without parsing a cmd.exe script.
func writeCodexLauncher(dir, codex string, args []string) (string, error) {
	command := append([]string{codex}, args...)
	settings, err := json.Marshal(command)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "launcher.json"), settings, 0600); err != nil {
		return "", err
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	launcher := filepath.Join(dir, launcherName)
	if err := os.Link(exe, launcher); err == nil {
		return launcher, nil
	}
	// The service executable and its private state can be on different volumes.
	source, err := os.Open(exe)
	if err != nil {
		return "", err
	}
	defer source.Close()
	target, err := os.OpenFile(launcher, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		return "", err
	}
	_, err = io.Copy(target, source)
	return launcher, errors.Join(err, target.Close())
}

func init() {
	exe, err := os.Executable()
	if err != nil || !strings.EqualFold(filepath.Base(exe), launcherName) {
		return
	}
	settings, err := os.ReadFile(filepath.Join(filepath.Dir(exe), "launcher.json"))
	var argv []string
	if err == nil {
		err = json.Unmarshal(settings, &argv)
	}
	if err != nil || len(argv) == 0 || !filepath.IsAbs(argv[0]) {
		fmt.Fprintln(os.Stderr, "Invalid Gomlin Codex launcher configuration")
		os.Exit(1)
	}
	cmd := exec.Command(argv[0], append(argv[1:], os.Args[1:]...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err = cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			os.Exit(exit.ExitCode())
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

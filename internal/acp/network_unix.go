//go:build unix

package acp

import (
	"os"
	"path/filepath"
	"strings"
)

const codexBinary = "codex"

func writeCodexLauncher(dir, codex string, args []string) (string, error) {
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
	command := []string{quote(codex)}
	for _, arg := range args {
		command = append(command, quote(arg))
	}
	launcher := filepath.Join(dir, "codex")
	script := "#!/bin/sh\nexec " + strings.Join(command, " ") + " \"$@\"\n"
	return launcher, os.WriteFile(launcher, []byte(script), 0700)
}

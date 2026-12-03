package engine

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/gomnium/gomlin/internal/winprocess"
)

func runCommand(ctx context.Context, cmd *exec.Cmd, output io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer r.Close()
	child, err := winprocess.Start(cmd, nil, w, w)
	w.Close()
	if err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { _ = child.Kill() })
	defer stop()

	copied := make(chan error, 1)
	go func() {
		_, err := io.Copy(output, r)
		copied <- err
	}()
	err = child.Wait()
	readErr := <-copied
	if err != nil {
		return err
	}
	return readErr
}

// verify_command uses the same POSIX shell syntax on every host. Ask Git for
// Windows for its bundled shell, including on installations outside Program Files.
func verifyCommand(ctx context.Context, dir, script string) (string, error) {
	shell, err := command(ctx, dir, "git", "var", "GIT_SHELL_PATH")
	if err != nil {
		return "", fmt.Errorf("locate the Git for Windows shell: %w", err)
	}
	shell = filepath.FromSlash(shell)
	if !filepath.IsAbs(shell) {
		return "", fmt.Errorf("Git for Windows returned a non-absolute shell path: %q", shell)
	}
	return command(ctx, dir, shell, "-c", script)
}

package acp

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"syscall"

	"github.com/gomnium/gomlin/internal/winprocess"
	"golang.org/x/sys/windows"
)

func startAdapter(ctx context.Context, argv, env []string, cwd string, stdin, stdout *os.File) (func() error, io.Closer, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir, cmd.Env = cwd, env
	p, err := winprocess.Start(cmd, stdin, stdout, nil)
	if err != nil {
		return nil, nil, err
	}
	return p.Wait, p, nil
}

func normalizePipeWriteError(err error) error {
	if errors.Is(err, windows.ERROR_BROKEN_PIPE) || errors.Is(err, windows.ERROR_NO_DATA) {
		return errors.Join(syscall.EPIPE, err)
	}
	return err
}

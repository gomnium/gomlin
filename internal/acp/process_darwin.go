package acp

import (
	"context"
	"os"
	"os/exec"
	"syscall"
)

// The watch pipe allows Close to terminate the adapter's process group.
func startAdapter(ctx context.Context, argv, env []string, cwd string, in, out *os.File) (func() error, *os.File, error) {
	r, w, e := os.Pipe()
	if e != nil {
		return nil, nil, e
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = cwd
	cmd.Env = env
	cmd.Stdin = in
	cmd.Stdout = out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if e = cmd.Start(); e != nil {
		r.Close()
		w.Close()
		return nil, nil, e
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		var b [1]byte
		r.Read(b[:])
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Process.Kill()
		r.Close()
	}()
	return func() error { e := cmd.Wait(); w.Close(); <-done; return e }, w, nil
}

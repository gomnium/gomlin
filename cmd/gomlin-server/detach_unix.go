//go:build unix

package main

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

func configureDetached(cmd *exec.Cmd, pipe *os.File) error {
	cmd.Env = append(cmd.Environ(), startupEnv+"=3")
	cmd.ExtraFiles = []*os.File{pipe}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return nil
}

func inheritedPipe(value string) (*os.File, error) {
	if value != "3" {
		return nil, fmt.Errorf("invalid startup descriptor %q", value)
	}
	syscall.CloseOnExec(3)
	return os.NewFile(3, "startup"), nil
}

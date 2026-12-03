//go:build unix

package filelock

import (
	"os"

	"golang.org/x/sys/unix"
)

// Try takes an exclusive, nonblocking lock until file is closed.
func Try(file *os.File) error {
	return unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
}

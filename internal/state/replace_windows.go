package state

import (
	"os"

	"golang.org/x/sys/windows"
)

func replaceFile(tmp, path string) error {
	from, err := windows.UTF16PtrFromString(tmp)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	// The temp file is already flushed and lives in the same directory.
	// Request a write-through rename; FlushFileBuffers on a directory fails.
	if err := windows.MoveFileEx(from, to, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH); err != nil {
		return &os.LinkError{Op: "replace", Old: tmp, New: path, Err: err}
	}
	return nil
}

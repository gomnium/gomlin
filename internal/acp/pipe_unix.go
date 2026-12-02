//go:build unix

package acp

func normalizePipeWriteError(err error) error { return err }

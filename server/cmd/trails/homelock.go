package main

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// lockHome takes the exclusive lock that says "a server runs on this home" and returns the file that holds it; closing the file, or the process ending, releases it.
// It returns nil, false when another process holds the lock. The lock is taken before any database is opened, so of two starts at the same moment one gets it and the other opens nothing.
func lockHome(home string) (*os.File, bool, error) {
	f, err := os.OpenFile(filepath.Join(home, "server.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return f, true, nil
}

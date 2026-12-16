package mapwrite

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
)

// locks holds one mutex per checkout, keyed by its real path, for the goroutines of this process; flock on the .trail folder holds every other process.
var locks sync.Map

// held is a checkout's .trail/, or this machine's private folder, while this process holds it for one change.
type held struct {
	top string
	fs  *fsys
	dir *os.File
	mu  *sync.Mutex
	// report is what recover found when the lock was taken
	report SyncReport
}

// lock takes the checkout's lock: this process's mutex for it, then an exclusive flock on its .trail folder, which a second server or a CLI command takes too. A change a crash left half done is finished before anything else (see recover).
func lock(top string) (*held, error) { return lockAt(top, ".trail") }

// lockAt locks the folder sub of top the same way.
func lockAt(top, sub string) (*held, error) {
	real, err := filepath.EvalSymlinks(top)
	if err != nil {
		return nil, err
	}
	m, _ := locks.LoadOrStore(filepath.Join(real, sub), new(sync.Mutex))
	mu := m.(*sync.Mutex)
	mu.Lock()
	f, err := openFS(real, sub)
	if err != nil {
		mu.Unlock()
		return nil, err
	}
	d, err := f.root.Open(sub)
	if err != nil {
		f.close()
		mu.Unlock()
		return nil, err
	}
	if err := syscall.Flock(int(d.Fd()), syscall.LOCK_EX); err != nil {
		d.Close()
		f.close()
		mu.Unlock()
		return nil, fmt.Errorf("locking %s/%s: %w", real, sub, err)
	}
	h := &held{top: real, fs: f, dir: d, mu: mu}
	if err := h.recover(); err != nil {
		h.release()
		return nil, err
	}
	return h, nil
}

func (h *held) release() {
	syscall.Flock(int(h.dir.Fd()), syscall.LOCK_UN)
	h.dir.Close()
	h.fs.close()
	h.mu.Unlock()
}

// Recover takes the checkout's lock once, which finishes a change a crash interrupted and removes what it left behind; the server and every command call it before they read.
func Recover(top string) error {
	h, err := lock(top)
	if err != nil {
		return err
	}
	h.release()
	return nil
}

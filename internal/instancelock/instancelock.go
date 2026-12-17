// Package instancelock prevents two webaiclip runs from pasting at the same
// time. This avoids repeated global hotkeys (or a collision between the
// global hotkey and the injected paste shortcut) spawning concurrent instances
// that overwrite each other's clipboard.
package instancelock

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/unix"
)

// ErrBusy indicates that another instance already holds the lock.
var ErrBusy = errors.New("another webaiclip instance is already running")

// DefaultPath returns the path to the user's lock file.
func DefaultPath() string {
	if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" {
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			return filepath.Join(dir, "webaiclip.lock")
		}
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("webaiclip-%d.lock", os.Getuid()))
}

// Lock is an exclusive flock-based lock. The system also releases the lock if
// the process exits without calling Release.
type Lock struct {
	file *os.File
}

// Acquire tries to acquire the lock without blocking. When another instance is
// active, it returns ErrBusy.
func Acquire(path string) (*Lock, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open lock file %s: %w", path, err)
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EAGAIN) {
			return nil, ErrBusy
		}
		return nil, fmt.Errorf("acquire lock %s: %w", path, err)
	}
	// Informational content for diagnostics; the flock provides exclusion.
	_ = f.Truncate(0)
	_, _ = f.WriteAt([]byte(strconv.Itoa(os.Getpid())+"\n"), 0)
	return &Lock{file: f}, nil
}

// Release releases the lock. It is safe to call more than once.
func (l *Lock) Release() error {
	if l == nil || l.file == nil {
		return nil
	}
	f := l.file
	l.file = nil
	unlockErr := unix.Flock(int(f.Fd()), unix.LOCK_UN)
	closeErr := f.Close()
	if unlockErr != nil {
		return fmt.Errorf("release lock: %w", unlockErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close lock: %w", closeErr)
	}
	return nil
}

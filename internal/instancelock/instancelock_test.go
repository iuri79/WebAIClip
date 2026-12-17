package instancelock

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAcquireBusyAndRelease(t *testing.T) {
	path := filepath.Join(t.TempDir(), "webaiclip.lock")

	first, err := Acquire(path)
	if err != nil {
		t.Fatalf("first Acquire: %v", err)
	}
	if _, err := Acquire(path); !errors.Is(err, ErrBusy) {
		t.Fatalf("second Acquire = %v, expected ErrBusy", err)
	}
	if err := first.Release(); err != nil {
		t.Fatalf("Release: %v", err)
	}
	// Release is idempotent.
	if err := first.Release(); err != nil {
		t.Fatalf("second Release: %v", err)
	}

	again, err := Acquire(path)
	if err != nil {
		t.Fatalf("Acquire after Release: %v", err)
	}
	if err := again.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestDefaultPathUsesXDGRuntimeDir(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", dir)
	got := DefaultPath()
	want := filepath.Join(dir, "webaiclip.lock")
	if got != want {
		t.Fatalf("DefaultPath = %q, expected %q", got, want)
	}
}

func TestDefaultPathFallback(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "")
	got := DefaultPath()
	if !strings.Contains(filepath.Base(got), "webaiclip-") {
		t.Fatalf("DefaultPath without XDG_RUNTIME_DIR = %q", got)
	}
	if _, err := os.Stat(filepath.Dir(got)); err != nil {
		t.Fatalf("lock directory does not exist: %v", err)
	}
}

// Package clipboard reads and writes the clipboard on Linux, supporting
// Wayland (wl-clipboard) and X11 (xclip).
package clipboard

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// ErrNoContent indicates that the clipboard is empty or has no owner.
var ErrNoContent = errors.New("clipboard has no content")

// Clipboard is the abstraction used by the paste orchestrator.
type Clipboard interface {
	// Types lists the MIME types currently offered. It returns (nil, nil)
	// when the clipboard is empty.
	Types(ctx context.Context) ([]string, error)
	// Read reads the bytes of the given MIME type.
	Read(ctx context.Context, mime string) ([]byte, error)
	// Write puts data on the clipboard with the given MIME type.
	Write(ctx context.Context, mime string, data []byte) error
	// WriteText puts plain UTF-8 text on the clipboard.
	WriteText(ctx context.Context, text string) error
}

// New creates the clipboard backend according to the graphical environment.
// backend accepts "auto", "wayland", or "x11".
func New(backend string) (Clipboard, error) {
	switch backend {
	case "", "auto":
		return newAuto()
	case "wayland":
		return newWayland()
	case "x11":
		return newX11()
	default:
		return nil, fmt.Errorf("invalid clipboard backend: %q (use auto, wayland, or x11)", backend)
	}
}

func newAuto() (Clipboard, error) {
	var errs []string
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		cb, err := newWayland()
		if err == nil {
			return cb, nil
		}
		errs = append(errs, err.Error())
		if os.Getenv("DISPLAY") == "" {
			return nil, fmt.Errorf("Wayland detected, but wl-clipboard is not available: %s", err)
		}
	}
	if os.Getenv("DISPLAY") != "" {
		cb, err := newX11()
		if err == nil {
			return cb, nil
		}
		errs = append(errs, err.Error())
	}
	if len(errs) == 0 {
		return nil, errors.New("no graphical environment detected (WAYLAND_DISPLAY and DISPLAY are empty)")
	}
	return nil, fmt.Errorf("could not access the clipboard: %s", strings.Join(errs, "; "))
}

func requireBinaries(names ...string) error {
	var missing []string
	for _, name := range names {
		if _, err := exec.LookPath(name); err != nil {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("missing program(s): %s", strings.Join(missing, ", "))
	}
	return nil
}

func isNoContentMessage(stderr string) bool {
	s := strings.ToLower(stderr)
	return strings.Contains(s, "nothing is copied") ||
		strings.Contains(s, "no selection") ||
		strings.Contains(s, "not available")
}

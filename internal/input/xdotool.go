package input

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
)

type xdotoolInjector struct {
	bin      string
	shortcut string
}

func openXdotool(shortcut Shortcut) (*xdotoolInjector, error) {
	bin, err := exec.LookPath("xdotool")
	if err != nil {
		return nil, errors.New("xdotool not found in PATH")
	}
	if os.Getenv("DISPLAY") == "" {
		return nil, errors.New("DISPLAY is not set; xdotool only works on X11/XWayland")
	}
	return &xdotoolInjector{bin: bin, shortcut: shortcut.Xdotool}, nil
}

func (x *xdotoolInjector) Paste(ctx context.Context) error {
	// --clearmodifiers prevents a still-pressed modifier from the global
	// shortcut (e.g. Meta) from mixing with the injected Ctrl+V.
	if err := runCommand(ctx, x.bin, []string{"key", "--clearmodifiers", x.shortcut}); err != nil {
		return fmt.Errorf("xdotool key %s: %w", x.shortcut, err)
	}
	return nil
}

func (x *xdotoolInjector) Close() error { return nil }

package clipboard

import (
	"context"
	"fmt"
	"strings"
)

// waylandClipboard uses wl-copy/wl-paste from the wl-clipboard package.
type waylandClipboard struct{}

func newWayland() (Clipboard, error) {
	if err := requireBinaries("wl-paste", "wl-copy"); err != nil {
		return nil, fmt.Errorf("wl-clipboard unavailable (%v); install the wl-clipboard package", err)
	}
	return &waylandClipboard{}, nil
}

// PlainTextMIME is the type used when placing text chunks on the Wayland
// clipboard.
const PlainTextMIME = "text/plain;charset=utf-8"

func (w *waylandClipboard) Types(ctx context.Context) ([]string, error) {
	stdout, stderr, err := runRead(ctx, "wl-paste", "--list-types")
	if err != nil {
		if isNoContentMessage(stderr) {
			return nil, nil
		}
		return nil, fmt.Errorf("wl-paste --list-types: %w: %s", err, strings.TrimSpace(stderr))
	}
	var types []string
	for _, line := range strings.Split(stdout, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			types = append(types, line)
		}
	}
	return types, nil
}

func (w *waylandClipboard) Read(ctx context.Context, mime string) ([]byte, error) {
	stdout, stderr, err := runRead(ctx, "wl-paste", "--no-newline", "--type", mime)
	if err != nil {
		if isNoContentMessage(stderr) {
			return nil, ErrNoContent
		}
		return nil, fmt.Errorf("wl-paste --type %s: %w: %s", mime, err, strings.TrimSpace(stderr))
	}
	return []byte(stdout), nil
}

func (w *waylandClipboard) Write(ctx context.Context, mime string, data []byte) error {
	if err := runForking(ctx, "wl-copy", []string{"--type", mime}, data); err != nil {
		return fmt.Errorf("wl-copy --type %s: %w", mime, err)
	}
	return nil
}

func (w *waylandClipboard) WriteText(ctx context.Context, text string) error {
	return w.Write(ctx, PlainTextMIME, []byte(text))
}

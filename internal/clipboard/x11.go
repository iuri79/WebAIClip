package clipboard

import (
	"context"
	"fmt"
	"strings"
)

// x11Clipboard uses xclip to read and write the X11 CLIPBOARD selection.
// It also works for X11/XWayland windows when an X server is available.
type x11Clipboard struct{}

func newX11() (Clipboard, error) {
	if err := requireBinaries("xclip"); err != nil {
		return nil, fmt.Errorf("xclip unavailable (%v); install the xclip package", err)
	}
	return &x11Clipboard{}, nil
}

func (x *x11Clipboard) Types(ctx context.Context) ([]string, error) {
	stdout, stderr, err := runRead(ctx, "xclip", "-selection", "clipboard", "-out", "-target", "TARGETS")
	if err != nil {
		if isNoContentMessage(stderr) {
			return nil, nil
		}
		return nil, fmt.Errorf("xclip TARGETS: %w: %s", err, strings.TrimSpace(stderr))
	}
	var types []string
	for _, line := range strings.Split(stdout, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			types = append(types, line)
		}
	}
	return types, nil
}

func (x *x11Clipboard) Read(ctx context.Context, mime string) ([]byte, error) {
	stdout, stderr, err := runRead(ctx, "xclip", "-selection", "clipboard", "-out", "-target", mime)
	if err != nil {
		if isNoContentMessage(stderr) {
			return nil, ErrNoContent
		}
		return nil, fmt.Errorf("xclip -target %s: %w: %s", mime, err, strings.TrimSpace(stderr))
	}
	return []byte(stdout), nil
}

func (x *x11Clipboard) Write(ctx context.Context, mime string, data []byte) error {
	if err := runForking(ctx, "xclip", []string{"-selection", "clipboard", "-in", "-target", mime}, data); err != nil {
		return fmt.Errorf("xclip -target %s: %w", mime, err)
	}
	return nil
}

// WriteText writes as UTF8_STRING, a target X11 applications recognize as
// Unicode text.
func (x *x11Clipboard) WriteText(ctx context.Context, text string) error {
	return x.Write(ctx, "UTF8_STRING", []byte(text))
}

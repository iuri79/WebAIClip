// Package input simulates the paste shortcut (Ctrl+V by default) on Linux.
//
// Available backends:
//   - uinput: native virtual keyboard via /dev/uinput (no daemon required);
//   - ydotool: uses the ydotoold daemon;
//   - xdotool: uses xdotool (X11/XWayland).
package input

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// DefaultKeyDelay is how long keys stay pressed before being released.
const DefaultKeyDelay = 12 * time.Millisecond

// Injector sends the paste shortcut to the focused window.
type Injector interface {
	Paste(ctx context.Context) error
	Close() error
}

// Options configures the keyboard injector setup.
type Options struct {
	Shortcut     string
	Backend      string // auto, uinput, ydotool, or xdotool
	KeyDelay     time.Duration
	UinputSettle time.Duration
}

// Open selects and initializes the keyboard injection backend.
func Open(opt Options) (Injector, error) {
	shortcut, err := ParseShortcut(opt.Shortcut)
	if err != nil {
		return nil, err
	}
	if opt.KeyDelay <= 0 {
		opt.KeyDelay = DefaultKeyDelay
	}
	if opt.UinputSettle < 0 {
		opt.UinputSettle = 0
	}

	switch opt.Backend {
	case "uinput":
		inj, err := openUinput(shortcut, opt.UinputSettle, opt.KeyDelay)
		if err != nil {
			return nil, fmt.Errorf("uinput backend: %w", err)
		}
		return inj, nil
	case "ydotool":
		inj, err := openYdotool(shortcut, opt.KeyDelay)
		if err != nil {
			return nil, fmt.Errorf("ydotool backend: %w", err)
		}
		return inj, nil
	case "xdotool":
		inj, err := openXdotool(shortcut)
		if err != nil {
			return nil, fmt.Errorf("xdotool backend: %w", err)
		}
		return inj, nil
	case "", "auto":
		return openAuto(shortcut, opt)
	default:
		return nil, fmt.Errorf("invalid keyboard backend: %q (use auto, uinput, ydotool, or xdotool)", opt.Backend)
	}
}

// openAuto tries, in this order: ydotool (if the daemon is already running),
// uinput (native), and xdotool (only if DISPLAY is set and the binary is
// installed).
func openAuto(shortcut Shortcut, opt Options) (Injector, error) {
	var errs []string

	if ydotoolReady() {
		inj, err := openYdotool(shortcut, opt.KeyDelay)
		if err == nil {
			return inj, nil
		}
		errs = append(errs, "ydotool: "+err.Error())
	}

	inj, err := openUinput(shortcut, opt.UinputSettle, opt.KeyDelay)
	if err == nil {
		return inj, nil
	}
	errs = append(errs, "uinput: "+err.Error())

	if os.Getenv("DISPLAY") != "" {
		if _, lookErr := exec.LookPath("xdotool"); lookErr == nil {
			inj, err := openXdotool(shortcut)
			if err == nil {
				return inj, nil
			}
			errs = append(errs, "xdotool: "+err.Error())
		}
	}

	return nil, fmt.Errorf("no keyboard backend available (%s). "+
		"Allow access to /dev/uinput (input group + udev rule; see the README), "+
		"start ydotoold, or install xdotool on X11", strings.Join(errs, "; "))
}

// runCommand runs an injection utility (one that does not fork into a daemon).
func runCommand(ctx context.Context, name string, args []string, extraEnv ...string) error {
	tctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(tctx, name, args...)
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		detail := strings.TrimSpace(string(out))
		if detail != "" {
			return fmt.Errorf("%s: %w: %s", name, err, detail)
		}
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

func errNoYdotool(err error) error {
	if err == nil {
		return errors.New("ydotool not found in PATH")
	}
	return fmt.Errorf("ydotool not found in PATH (%v)", err)
}

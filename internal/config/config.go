// Package config loads and validates the webaiclip configuration.
package config

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// DefaultTemplate is the content written when no configuration file exists
// yet. Its values match Default().
const DefaultTemplate = `# webaiclip configuration
#
# Maximum number of characters (visible Unicode characters, i.e. graphemes)
# pasted per chunk. If the clipboard text is longer than this, it is pasted in
# successive chunks.
chunk_chars = 15000

# Interval, in seconds, between pasting one chunk and the next.
# Accepts decimals (e.g. 0.5). If lower than clipboard_settle_ms, that
# safety minimum takes precedence.
interval_seconds = 1.0

# Restore the original clipboard contents after pasting finishes.
restore_clipboard = true

# Keyboard shortcut injected to paste. Defaults to Ctrl+V.
# In terminals (Konsole, Alacritty, etc.) "ctrl+shift+v" is usually needed.
# IMPORTANT: set this to the paste shortcut of the target application, NEVER
# the same global hotkey that invokes webaiclip. If they match, the injected
# key re-triggers the global shortcut and webaiclip is invoked again in a loop.
paste_shortcut = "ctrl+v"

# How to simulate the paste shortcut:
#   "auto"    -> ydotool (if the daemon is running), else uinput, else xdotool
#   "uinput"  -> native virtual keyboard via /dev/uinput (no daemon needed)
#   "ydotool" -> uses the ydotoold daemon
#   "xdotool" -> uses xdotool (X11/XWayland only)
input_backend = "auto"

# Delays in milliseconds. Usually no need to change.
# Initial wait for the user to release the global shortcut keys.
start_delay_ms = 120
# Wait after putting a chunk in the clipboard before sending the paste shortcut.
clipboard_settle_ms = 60
# Wait after the last paste before restoring the original clipboard.
final_hold_ms = 300
# Wait for the desktop environment to recognize the virtual keyboard (uinput).
uinput_settle_ms = 200
`

// Config holds the webaiclip options.
type Config struct {
	// ChunkChars is the maximum number of graphemes pasted per chunk.
	ChunkChars int `toml:"chunk_chars"`
	// IntervalSeconds is the interval between chunks, in seconds. The
	// effective interval is never shorter than ClipboardSettleMs.
	IntervalSeconds float64 `toml:"interval_seconds"`
	// RestoreClipboard restores the original clipboard at the end.
	RestoreClipboard bool `toml:"restore_clipboard"`
	// PasteShortcut is the shortcut injected, for example "ctrl+v".
	PasteShortcut string `toml:"paste_shortcut"`
	// InputBackend selects the keyboard injection backend.
	InputBackend string `toml:"input_backend"`

	StartDelayMs      int `toml:"start_delay_ms"`
	ClipboardSettleMs int `toml:"clipboard_settle_ms"`
	FinalHoldMs       int `toml:"final_hold_ms"`
	UinputSettleMs    int `toml:"uinput_settle_ms"`
}

// Default returns the default configuration.
func Default() Config {
	return Config{
		ChunkChars:        15000,
		IntervalSeconds:   1.0,
		RestoreClipboard:  true,
		PasteShortcut:     "ctrl+v",
		InputBackend:      "auto",
		StartDelayMs:      120,
		ClipboardSettleMs: 60,
		FinalHoldMs:       300,
		UinputSettleMs:    200,
	}
}

// Interval returns the interval between chunks as a time.Duration.
func (c Config) Interval() time.Duration {
	return secondsToDuration(c.IntervalSeconds)
}

// StartDelay returns the initial wait.
func (c Config) StartDelay() time.Duration { return msToDuration(c.StartDelayMs) }

// ClipboardSettle returns the wait after setting the clipboard.
func (c Config) ClipboardSettle() time.Duration { return msToDuration(c.ClipboardSettleMs) }

// FinalHold returns the wait before restoring the clipboard.
func (c Config) FinalHold() time.Duration { return msToDuration(c.FinalHoldMs) }

// UinputSettle returns the virtual keyboard recognition wait.
func (c Config) UinputSettle() time.Duration { return msToDuration(c.UinputSettleMs) }

func secondsToDuration(s float64) time.Duration {
	return time.Duration(math.Round(s * float64(time.Second)))
}

func msToDuration(ms int) time.Duration {
	return time.Duration(ms) * time.Millisecond
}

// DefaultPath returns the default configuration file path, following XDG:
// $XDG_CONFIG_HOME/webaiclip/config.toml or ~/.config/webaiclip/config.toml.
func DefaultPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("could not determine the user config directory: %w", err)
	}
	return filepath.Join(dir, "webaiclip", "config.toml"), nil
}

// Decode parses the TOML contents of a configuration file. Missing keys receive
// default values; unknown keys are an error.
func Decode(data []byte) (Config, error) {
	cfg := Default()
	md, err := toml.Decode(string(data), &cfg)
	if err != nil {
		return Config{}, fmt.Errorf("syntax error in config file: %w", err)
	}
	if undecoded := md.Undecoded(); len(undecoded) > 0 {
		keys := make([]string, 0, len(undecoded))
		for _, k := range undecoded {
			keys = append(keys, k.String())
		}
		return Config{}, fmt.Errorf("unknown key(s) in config file: %s", strings.Join(keys, ", "))
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Load reads and validates a configuration file. A missing file returns an
// error satisfying errors.Is(err, os.ErrNotExist).
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	cfg, err := Decode(data)
	if err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

// WriteDefault creates the default configuration file at path without
// overwriting an existing file. It returns created=true if the file was
// created.
func WriteDefault(path string) (created bool, err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, fmt.Errorf("could not create config directory: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return false, nil
		}
		return false, fmt.Errorf("could not create %s: %w", path, err)
	}
	defer f.Close()
	if _, err := f.WriteString(DefaultTemplate); err != nil {
		return false, fmt.Errorf("could not write %s: %w", path, err)
	}
	if err := f.Sync(); err != nil {
		return false, fmt.Errorf("could not write %s: %w", path, err)
	}
	return true, nil
}

// Validate checks the accepted limits and values.
func (c Config) Validate() error {
	if c.ChunkChars < 1 {
		return fmt.Errorf("chunk_chars must be greater than or equal to 1 (got %d)", c.ChunkChars)
	}
	if math.IsNaN(c.IntervalSeconds) || math.IsInf(c.IntervalSeconds, 0) {
		return errors.New("interval_seconds must be a finite number")
	}
	if c.IntervalSeconds < 0 {
		return fmt.Errorf("interval_seconds cannot be negative (got %v)", c.IntervalSeconds)
	}
	if c.IntervalSeconds > 24*60*60 {
		return fmt.Errorf("interval_seconds is too large (maximum 86400 seconds, got %v)", c.IntervalSeconds)
	}
	if strings.TrimSpace(c.PasteShortcut) == "" {
		return errors.New("paste_shortcut cannot be empty")
	}
	switch c.InputBackend {
	case "auto", "uinput", "ydotool", "xdotool":
	default:
		return fmt.Errorf("invalid input_backend: %q (use auto, uinput, ydotool, or xdotool)", c.InputBackend)
	}
	for _, d := range []struct {
		name string
		ms   int
	}{
		{"start_delay_ms", c.StartDelayMs},
		{"clipboard_settle_ms", c.ClipboardSettleMs},
		{"final_hold_ms", c.FinalHoldMs},
		{"uinput_settle_ms", c.UinputSettleMs},
	} {
		if d.ms < 0 {
			return fmt.Errorf("%s cannot be negative (got %d)", d.name, d.ms)
		}
		if d.ms > 600_000 {
			return fmt.Errorf("%s is too large (maximum 600000, got %d)", d.name, d.ms)
		}
	}
	return nil
}

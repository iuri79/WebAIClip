package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDefaultTemplateMatchesDefaults(t *testing.T) {
	cfg, err := Decode([]byte(DefaultTemplate))
	if err != nil {
		t.Fatalf("Decode(DefaultTemplate): %v", err)
	}
	if cfg != Default() {
		t.Fatalf("template differs from Default():\ntemplate: %+v\ndefault:  %+v", cfg, Default())
	}
}

func TestDecodePartialKeepsDefaults(t *testing.T) {
	cfg, err := Decode([]byte("chunk_chars = 1000\ninterval_seconds = 0.25\n"))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	def := Default()
	if cfg.ChunkChars != 1000 {
		t.Errorf("ChunkChars = %d, expected 1000", cfg.ChunkChars)
	}
	if cfg.Interval() != 250*time.Millisecond {
		t.Errorf("Interval() = %v, expected 250ms", cfg.Interval())
	}
	if cfg.RestoreClipboard != def.RestoreClipboard {
		t.Errorf("RestoreClipboard = %v, expected default %v", cfg.RestoreClipboard, def.RestoreClipboard)
	}
	if cfg.PasteShortcut != def.PasteShortcut {
		t.Errorf("PasteShortcut = %q, expected default %q", cfg.PasteShortcut, def.PasteShortcut)
	}
	if cfg.ClipboardSettle() != def.ClipboardSettle() {
		t.Errorf("ClipboardSettle() = %v, expected default %v", cfg.ClipboardSettle(), def.ClipboardSettle())
	}
}

func TestDecodeIntervalAsInteger(t *testing.T) {
	cfg, err := Decode([]byte("interval_seconds = 2\n"))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if cfg.Interval() != 2*time.Second {
		t.Errorf("Interval() = %v, expected 2s", cfg.Interval())
	}
}

func TestDecodeExplicitZeroDisablesDelays(t *testing.T) {
	cfg, err := Decode([]byte(`
interval_seconds = 0
restore_clipboard = false
start_delay_ms = 0
clipboard_settle_ms = 0
final_hold_ms = 0
uinput_settle_ms = 0
`))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if cfg.Interval() != 0 || cfg.RestoreClipboard || cfg.StartDelay() != 0 ||
		cfg.ClipboardSettle() != 0 || cfg.FinalHold() != 0 || cfg.UinputSettle() != 0 {
		t.Fatalf("explicit zero/false values were not respected: %+v", cfg)
	}
}

func TestDecodeUnknownKeyFails(t *testing.T) {
	_, err := Decode([]byte("chunk_size = 100\n"))
	if err == nil {
		t.Fatal("expected an error for unknown key")
	}
	if !strings.Contains(err.Error(), "chunk_size") {
		t.Fatalf("error should mention the unknown key: %v", err)
	}
}

func TestDecodeInvalidValues(t *testing.T) {
	cases := map[string]string{
		"chunk zero":        "chunk_chars = 0\n",
		"negative chunk":    "chunk_chars = -5\n",
		"negative interval": "interval_seconds = -0.1\n",
		"huge interval":     "interval_seconds = 100000\n",
		"invalid backend":   "input_backend = \"magic\"\n",
		"empty shortcut":    "paste_shortcut = \"  \"\n",
		"negative delay":    "start_delay_ms = -1\n",
		"huge delay":        "final_hold_ms = 9999999\n",
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Decode([]byte(data)); err == nil {
				t.Fatalf("expected an error for %q", data)
			}
		})
	}
}

func TestDecodeSyntaxError(t *testing.T) {
	if _, err := Decode([]byte("chunk_chars = [\n")); err == nil {
		t.Fatal("expected a syntax error")
	}
}

func TestWriteDefaultDoesNotOverwrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "config.toml")
	created, err := WriteDefault(path)
	if err != nil || !created {
		t.Fatalf("WriteDefault: created=%v err=%v", created, err)
	}
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("chunk_chars = 7\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	created, err = WriteDefault(path)
	if err != nil || created {
		t.Fatalf("second call: created=%v err=%v", created, err)
	}
	after, _ := os.ReadFile(path)
	if string(after) != "chunk_chars = 7\n" {
		t.Fatalf("existing file was overwritten: %q", after)
	}
	if len(original) == 0 {
		t.Fatal("empty template")
	}
}

func TestLoadMissingFile(t *testing.T) {
	_, err := Load(filepath.Join(t.TempDir(), "does-not-exist.toml"))
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected os.ErrNotExist, got %v", err)
	}
}

func TestDefaultPathUsesXDG(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	got, err := DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, "webaiclip", "config.toml")
	if got != want {
		t.Fatalf("DefaultPath() = %q, expected %q", got, want)
	}
}

package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"webaiclip/internal/chunker"
	"webaiclip/internal/config"
	"webaiclip/internal/instancelock"
)

type testEnv struct {
	root       string
	binDir     string
	stateDir   string
	runtimeDir string
	logFile    string
	cfgPath    string
}

const wlPasteFake = `#!/bin/sh
while [ $# -gt 0 ]; do
  case "$1" in
    --list-types)
      /bin/cat "$FAKE_STATE/types"
      exit 0
      ;;
    --type)
      mime="$2"
      shift 2
      ;;
    --no-newline)
      shift
      ;;
    *)
      shift
      ;;
  esac
done
if [ -n "$mime" ] && [ ! -s "$FAKE_STATE/clip" ]; then
  printf 'Nothing is copied' >&2
  exit 1
fi
/bin/cat "$FAKE_STATE/clip"
`

const wlCopyFake = `#!/bin/sh
mime="$2"
/bin/cat > "$FAKE_STATE/clip"
size=$(/usr/bin/wc -c < "$FAKE_STATE/clip")
printf 'wl-copy %s %s\n' "$mime" "$size" >> "$FAKE_LOG"
`

const xdotoolFake = `#!/bin/sh
printf 'xdotool %s\n' "$*" >> "$FAKE_LOG"
`

func setupEnv(t *testing.T, types, clip string, cfg string) *testEnv {
	t.Helper()
	root := t.TempDir()
	e := &testEnv{
		root:       root,
		binDir:     filepath.Join(root, "bin"),
		stateDir:   filepath.Join(root, "state"),
		runtimeDir: filepath.Join(root, "runtime"),
		logFile:    filepath.Join(root, "log.txt"),
		cfgPath:    filepath.Join(root, "config.toml"),
	}
	for _, d := range []string{e.binDir, e.stateDir, e.runtimeDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeExec(t, filepath.Join(e.binDir, "wl-paste"), wlPasteFake)
	writeExec(t, filepath.Join(e.binDir, "wl-copy"), wlCopyFake)
	writeExec(t, filepath.Join(e.binDir, "xdotool"), xdotoolFake)
	if err := os.WriteFile(filepath.Join(e.stateDir, "types"), []byte(types), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.stateDir, "clip"), []byte(clip), 0o644); err != nil {
		t.Fatal(err)
	}
	if cfg != "" {
		if err := os.WriteFile(e.cfgPath, []byte(cfg), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", e.binDir)
	t.Setenv("WAYLAND_DISPLAY", "wayland-fake")
	t.Setenv("DISPLAY", ":77")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "xdg-config"))
	t.Setenv("XDG_RUNTIME_DIR", e.runtimeDir)
	t.Setenv("WEBAICLIP_CONFIG", "")
	t.Setenv("WEBAICLIP_CLIPBOARD_BACKEND", "")
	t.Setenv("FAKE_STATE", e.stateDir)
	t.Setenv("FAKE_LOG", e.logFile)
	return e
}

func writeExec(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

func (e *testEnv) log(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(e.logFile)
	if err != nil {
		if os.IsNotExist(err) {
			return ""
		}
		t.Fatal(err)
	}
	return string(b)
}

func (e *testEnv) clip(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(e.stateDir, "clip"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func baseCfg(extra string) string {
	return `chunk_chars = 10
interval_seconds = 0.01
restore_clipboard = true
paste_shortcut = "ctrl+v"
input_backend = "xdotool"
start_delay_ms = 0
clipboard_settle_ms = 0
final_hold_ms = 0
uinput_settle_ms = 0
` + extra
}

func runCLI(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errBuf bytes.Buffer
	code = run(context.Background(), args, &out, &errBuf)
	return code, out.String(), errBuf.String()
}

func TestVersion(t *testing.T) {
	code, out, errOut := runCLI(t, "--version")
	if code != 0 || strings.TrimSpace(out) != "webaiclip "+version || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
}

func TestInitConfig(t *testing.T) {
	root := t.TempDir()
	cfgPath := filepath.Join(root, "cfg", "config.toml")
	code, out, errOut := runCLI(t, "--init-config", "--config", cfgPath)
	if code != 0 || !strings.Contains(out, "created") || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != config.DefaultTemplate {
		t.Fatal("created content differs from the default template")
	}
	// A second call does not overwrite.
	custom := "chunk_chars = 42\n"
	if err := os.WriteFile(cfgPath, []byte(custom), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, _ = runCLI(t, "--init-config", "--config", cfgPath)
	if code != 0 || !strings.Contains(out, "already exists") {
		t.Fatalf("second call: code=%d out=%q", code, out)
	}
	after, _ := os.ReadFile(cfgPath)
	if string(after) != custom {
		t.Fatalf("existing file was modified: %q", after)
	}
}

func TestFirstRunCreatesDefaultConfigAndDryRun(t *testing.T) {
	long := strings.Repeat("x", 25)
	e := setupEnv(t, "text/plain;charset=utf-8\ntext/plain\n", long, "")

	code, out, errOut := runCLI(t, "--dry-run")
	if code != 0 {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	// Dry-run must not call wl-copy or xdotool.
	if log := e.log(t); log != "" {
		t.Errorf("dry-run had side effects: %q", log)
	}
	if e.clip(t) != long {
		t.Error("clipboard was changed during dry-run")
	}
	// With the defaults (chunk 15000), 25 characters = a single paste.
	if !strings.Contains(out, "single paste") {
		t.Errorf("unexpected output:\n%s", out)
	}
	// The default configuration must have been created at the XDG path.
	cfgPath := filepath.Join(e.root, "xdg-config", "webaiclip", "config.toml")
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("default config was not created: %v", err)
	}
	if string(data) != config.DefaultTemplate {
		t.Error("created config differs from the template")
	}
}

func TestExplicitMissingConfigFails(t *testing.T) {
	e := setupEnv(t, "text/plain\n", "abc", "")
	missing := filepath.Join(e.root, "does-not-exist.toml")
	code, _, errOut := runCLI(t, "--config", missing)
	if code != 1 || !strings.Contains(errOut, "not found") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	if e.log(t) != "" {
		t.Error("should not touch the clipboard")
	}
}

func TestEnvConfigMissingFails(t *testing.T) {
	e := setupEnv(t, "text/plain\n", "abc", "")
	t.Setenv("WEBAICLIP_CONFIG", filepath.Join(e.root, "missing.toml"))
	code, _, errOut := runCLI(t, "--dry-run")
	if code != 1 || !strings.Contains(errOut, "not found") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
}

func TestUnknownConfigKeyFails(t *testing.T) {
	e := setupEnv(t, "text/plain\n", "abc", baseCfg("chunk_size = 5\n"))
	code, _, errOut := runCLI(t, "--config", e.cfgPath)
	if code != 1 || !strings.Contains(errOut, "chunk_size") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	if e.log(t) != "" {
		t.Error("should not paste with invalid configuration")
	}
}

func TestInvalidShortcutFailsBeforeClipboard(t *testing.T) {
	cfg := strings.Replace(baseCfg(""), `paste_shortcut = "ctrl+v"`, `paste_shortcut = "v"`, 1)
	e := setupEnv(t, "text/plain\n", "abc", cfg)
	code, _, errOut := runCLI(t, "--config", e.cfgPath)
	if code != 1 || !strings.Contains(errOut, "shortcut") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	if e.log(t) != "" {
		t.Error("should not touch the clipboard")
	}
}

func TestDryRunLongTextPlan(t *testing.T) {
	long := strings.Repeat("y", 45002)
	e := setupEnv(t, "text/plain;charset=utf-8\n", long, "")
	cfg := `chunk_chars = 15000
interval_seconds = 1.0
input_backend = "xdotool"
`
	if err := os.WriteFile(e.cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runCLI(t, "--config", e.cfgPath, "--dry-run", "--verbose")
	if code != 0 {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	for _, want := range []string{"4 chunks", "3 intervals of 1s", "chunk 4/4: 2 characters"} {
		if !strings.Contains(out, want) {
			t.Errorf("output does not contain %q:\n%s", want, out)
		}
	}
	if e.log(t) != "" {
		t.Errorf("dry-run had side effects: %q", e.log(t))
	}
	if !strings.Contains(errOut, "completed: mode=chunked") {
		t.Errorf("verbose without summary: %q", errOut)
	}
}

func TestEndToEndChunkedPasteWithFakeBackends(t *testing.T) {
	text := "0123456789abcdefghijklmno" // 25 characters
	e := setupEnv(t, "text/plain;charset=utf-8\ntext/plain\n", text, baseCfg(""))

	code, out, errOut := runCLI(t, "--config", e.cfgPath)
	if code != 0 {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	if out != "" || errOut != "" {
		t.Errorf("normal execution should be silent: out=%q err=%q", out, errOut)
	}

	wantLog := strings.Join([]string{
		"wl-copy text/plain;charset=utf-8 10",
		"xdotool key --clearmodifiers ctrl+v",
		"wl-copy text/plain;charset=utf-8 10",
		"xdotool key --clearmodifiers ctrl+v",
		"wl-copy text/plain;charset=utf-8 5",
		"xdotool key --clearmodifiers ctrl+v",
		"wl-copy text/plain;charset=utf-8 25",
		"",
	}, "\n")
	if got := e.log(t); got != wantLog {
		t.Fatalf("operation sequence differs:\n got:\n%s\nwant:\n%s", got, wantLog)
	}
	if got := e.clip(t); got != text {
		t.Errorf("final clipboard = %q, expected original %q", got, text)
	}
}

func TestEndToEndNonTextPastesNormally(t *testing.T) {
	e := setupEnv(t, "image/png\nchromium/x-web-custom-data\n", "binary-data", baseCfg(""))

	code, _, errOut := runCLI(t, "--config", e.cfgPath)
	if code != 0 {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	wantLog := "xdotool key --clearmodifiers ctrl+v\n"
	if got := e.log(t); got != wantLog {
		t.Errorf("log = %q, expected %q", got, wantLog)
	}
	if got := e.clip(t); got != "binary-data" {
		t.Errorf("clipboard should not be changed: %q", got)
	}
}

func TestEndToEndShortTextPastesOnceUntouched(t *testing.T) {
	e := setupEnv(t, "text/plain;charset=utf-8\n", "short", baseCfg(""))

	code, _, errOut := runCLI(t, "--config", e.cfgPath)
	if code != 0 {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	if got := e.log(t); got != "xdotool key --clearmodifiers ctrl+v\n" {
		t.Errorf("log = %q", got)
	}
	if got := e.clip(t); got != "short" {
		t.Errorf("clipboard changed: %q", got)
	}
}

func TestEndToEndPreservesSpecialCharsAcrossChunks(t *testing.T) {
	text := "line 1\r\nline 2\n\tend 😀 e\u0301"
	cfg := strings.Replace(baseCfg(""), "chunk_chars = 10", "chunk_chars = 7", 1)
	e := setupEnv(t, "text/plain;charset=utf-8\n", text, cfg)

	code, _, errOut := runCLI(t, "--config", e.cfgPath)
	if code != 0 {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
	chunks := chunker.Split(text, 7)
	if len(chunks) != 4 {
		t.Fatalf("expected 4 chunks, chunker returned %d: %q", len(chunks), chunks)
	}
	var wantLog strings.Builder
	for _, c := range chunks {
		fmt.Fprintf(&wantLog, "wl-copy text/plain;charset=utf-8 %d\n", len(c))
		wantLog.WriteString("xdotool key --clearmodifiers ctrl+v\n")
	}
	fmt.Fprintf(&wantLog, "wl-copy text/plain;charset=utf-8 %d\n", len(text))
	if got := e.log(t); got != wantLog.String() {
		t.Fatalf("sequence differs:\n got:\n%s\nwant:\n%s", got, wantLog.String())
	}
	if got := e.clip(t); got != text {
		t.Errorf("final clipboard = %q, expected %q", got, text)
	}
}

func TestMissingClipboardTools(t *testing.T) {
	e := setupEnv(t, "text/plain\n", "abc", baseCfg(""))
	// Remove the wl-clipboard fakes: the Wayland backend must report them missing.
	for _, name := range []string{"wl-paste", "wl-copy"} {
		if err := os.Remove(filepath.Join(e.binDir, name)); err != nil {
			t.Fatal(err)
		}
	}
	// Without a usable DISPLAY for X11 (xclip does not exist either), the error must mention wl-clipboard.
	code, _, errOut := runCLI(t, "--config", e.cfgPath)
	if code != 1 || !strings.Contains(errOut, "wl-clipboard") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
}

func TestConcurrentInvocationIgnored(t *testing.T) {
	text := "0123456789abcdefghijklmno"
	e := setupEnv(t, "text/plain;charset=utf-8\n", text, baseCfg(""))

	held, err := instancelock.Acquire(filepath.Join(e.runtimeDir, "webaiclip.lock"))
	if err != nil {
		t.Fatalf("acquire test lock: %v", err)
	}
	code, out, errOut := runCLI(t, "--config", e.cfgPath)
	if code != 0 || out != "" || !strings.Contains(errOut, "in progress") {
		t.Fatalf("concurrent call: code=%d out=%q err=%q", code, out, errOut)
	}
	if e.log(t) != "" {
		t.Errorf("concurrent call should not touch the clipboard/keyboard: %q", e.log(t))
	}
	if e.clip(t) != text {
		t.Errorf("clipboard changed by the concurrent call: %q", e.clip(t))
	}

	// Dry-run is read-only and must not be blocked by the lock.
	code, out, _ = runCLI(t, "--config", e.cfgPath, "--dry-run")
	if code != 0 || out == "" {
		t.Fatalf("dry-run with lock held: code=%d out=%q", code, out)
	}

	if err := held.Release(); err != nil {
		t.Fatalf("release test lock: %v", err)
	}
	code, _, errOut = runCLI(t, "--config", e.cfgPath)
	if code != 0 || errOut != "" {
		t.Fatalf("after releasing lock: code=%d stderr=%q", code, errOut)
	}
	if e.log(t) == "" {
		t.Error("run after releasing the lock should paste")
	}
}

func TestHelpExitsZero(t *testing.T) {
	code, _, errOut := runCLI(t, "--help")
	if code != 0 || !strings.Contains(errOut, "Usage: webaiclip") {
		t.Fatalf("--help: code=%d stderr=%q", code, errOut)
	}
}

func TestBadFlagsExit2(t *testing.T) {
	code, _, errOut := runCLI(t, "--does-not-exist")
	if code != 2 || errOut == "" {
		t.Fatalf("invalid flag: code=%d stderr=%q", code, errOut)
	}
	code, _, _ = runCLI(t, "extra")
	if code != 2 {
		t.Fatalf("extra argument: code=%d", code)
	}
}

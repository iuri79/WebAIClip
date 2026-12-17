package input

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

func TestParseShortcut(t *testing.T) {
	cases := []struct {
		spec    string
		keys    []uint16
		xdotool string
	}{
		{"ctrl+v", []uint16{29, 47}, "ctrl+v"},
		{"Ctrl + V", []uint16{29, 47}, "ctrl+v"},
		{"control+v", []uint16{29, 47}, "ctrl+v"},
		{"ctrl+shift+v", []uint16{29, 42, 47}, "ctrl+shift+v"},
		{"shift+insert", []uint16{42, 110}, "shift+Insert"},
		{"meta+v", []uint16{125, 47}, "super+v"},
		{"alt+super+v", []uint16{56, 125, 47}, "alt+super+v"},
	}
	for _, tc := range cases {
		got, err := ParseShortcut(tc.spec)
		if err != nil {
			t.Errorf("ParseShortcut(%q): %v", tc.spec, err)
			continue
		}
		if !reflect.DeepEqual(got.Keys, tc.keys) {
			t.Errorf("ParseShortcut(%q).Keys = %v, expected %v", tc.spec, got.Keys, tc.keys)
		}
		if got.Xdotool != tc.xdotool {
			t.Errorf("ParseShortcut(%q).Xdotool = %q, expected %q", tc.spec, got.Xdotool, tc.xdotool)
		}
	}
}

func TestParseShortcutInvalid(t *testing.T) {
	for _, spec := range []string{
		"", "   ", "v", "ctrl", "ctrl+v+b", "ctrl+ctrl+v", "ctrl+control+v",
		"ctrl+", "+v", "hyper+v", "ctrl+v+shift", "ctrl+insert+x",
	} {
		if _, err := ParseShortcut(spec); err == nil {
			t.Errorf("ParseShortcut(%q) should fail", spec)
		}
	}
}

func TestUinputStructLayouts(t *testing.T) {
	var ev inputEvent
	if unsafe.Offsetof(ev.Type) != unsafe.Sizeof(unix.Timeval{}) {
		t.Fatalf("inputEvent.Type tem offset %d, expected %d", unsafe.Offsetof(ev.Type), unsafe.Sizeof(unix.Timeval{}))
	}
	if unsafe.Sizeof(ev) != unsafe.Sizeof(unix.Timeval{})+8 {
		t.Fatalf("inputEvent tem %d bytes, expected %d", unsafe.Sizeof(ev), unsafe.Sizeof(unix.Timeval{})+8)
	}
	if unsafe.Sizeof(uinputSetup{}) != 92 {
		t.Fatalf("uinputSetup has %d bytes, expected 92", unsafe.Sizeof(uinputSetup{}))
	}
	// UI_DEV_SETUP = _IOW('U', 3, struct uinput_setup) = 0x405c5503
	const wantSetup = 0x405c5503
	if uiDevSetup != wantSetup {
		t.Fatalf("uiDevSetup = %#x, expected %#x", uiDevSetup, wantSetup)
	}
}

func writeScript(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestYdotoolBackend(t *testing.T) {
	dir := t.TempDir()
	sockPath := filepath.Join(dir, "ydotool.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	argsFile := filepath.Join(dir, "args.txt")
	sockFile := filepath.Join(dir, "sock.txt")
	writeScript(t, dir, "ydotool", `printf '%s\n' "$@" > "$FAKE_ARGS"; printf '%s' "$YDOTOOL_SOCKET" > "$FAKE_SOCK"`)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("YDOTOOL_SOCKET", sockPath)
	t.Setenv("FAKE_ARGS", argsFile)
	t.Setenv("FAKE_SOCK", sockFile)

	sc, _ := ParseShortcut("ctrl+shift+v")
	inj, err := openYdotool(sc, 12*time.Millisecond)
	if err != nil {
		t.Fatalf("openYdotool: %v", err)
	}
	if err := inj.Paste(context.Background()); err != nil {
		t.Fatalf("Paste: %v", err)
	}
	if err := inj.Close(); err != nil {
		t.Fatal(err)
	}
	args, _ := os.ReadFile(argsFile)
	want := "key\n--key-delay\n12\n29:1\n42:1\n47:1\n47:0\n42:0\n29:0\n"
	if string(args) != want {
		t.Errorf("ydotool arguments:\n got %q\nwant %q", args, want)
	}
	gotSock, _ := os.ReadFile(sockFile)
	if string(gotSock) != sockPath {
		t.Errorf("YDOTOOL_SOCKET = %q, expected %q", gotSock, sockPath)
	}
}

func TestYdotoolMissingDaemon(t *testing.T) {
	dir := t.TempDir()
	writeScript(t, dir, "ydotool", "exit 0")
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("YDOTOOL_SOCKET", filepath.Join(dir, "does-not-exist.sock"))
	if _, err := openYdotool(Shortcut{Keys: []uint16{29, 47}}, 0); err == nil || !strings.Contains(err.Error(), "ydotoold") {
		t.Fatalf("error = %v, expected mention of inactive ydotoold", err)
	}
}

func TestYdotoolReportsStderr(t *testing.T) {
	dir := t.TempDir()
	sockPath := filepath.Join(dir, "ydotool.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	writeScript(t, dir, "ydotool", `echo "daemon crashed" >&2; exit 1`)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("YDOTOOL_SOCKET", sockPath)
	inj, err := openYdotool(Shortcut{Keys: []uint16{29, 47}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	err = inj.Paste(context.Background())
	if err == nil || !strings.Contains(err.Error(), "daemon crashed") {
		t.Fatalf("error = %v, expected ydotool stderr", err)
	}
}

func TestXdotoolBackend(t *testing.T) {
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args.txt")
	writeScript(t, dir, "xdotool", `printf '%s\n' "$@" > "$FAKE_ARGS"`)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("DISPLAY", ":99")
	t.Setenv("FAKE_ARGS", argsFile)

	sc, _ := ParseShortcut("ctrl+v")
	inj, err := openXdotool(sc)
	if err != nil {
		t.Fatalf("openXdotool: %v", err)
	}
	if err := inj.Paste(context.Background()); err != nil {
		t.Fatalf("Paste: %v", err)
	}
	args, _ := os.ReadFile(argsFile)
	if want := "key\n--clearmodifiers\nctrl+v\n"; string(args) != want {
		t.Errorf("xdotool arguments = %q, expected %q", args, want)
	}

	t.Setenv("DISPLAY", "")
	if _, err := openXdotool(sc); err == nil {
		t.Error("xdotool without DISPLAY should fail")
	}
}

func TestOpenRejectsUnknownBackendAndBadShortcut(t *testing.T) {
	if _, err := Open(Options{Shortcut: "ctrl+v", Backend: "teleport"}); err == nil {
		t.Error("unknown backend should fail")
	}
	if _, err := Open(Options{Shortcut: "banana", Backend: "auto"}); err == nil {
		t.Error("invalid shortcut should fail")
	}
}

func TestRunCommandRespectsContext(t *testing.T) {
	dir := t.TempDir()
	writeScript(t, dir, "sleeper", "sleep 5")
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := runCommand(ctx, "sleeper", nil)
	if err == nil {
		t.Fatal("expected error with canceled context")
	}
	if !errors.Is(err, context.Canceled) && !strings.Contains(err.Error(), "canceled") && !strings.Contains(err.Error(), "killed") {
		t.Logf("error (acceptable): %v", err)
	}
}

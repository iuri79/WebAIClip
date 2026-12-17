package input

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

type ydotoolInjector struct {
	bin      string
	socket   string
	keys     []uint16
	keyDelay time.Duration
}

// ydotoolSocket resolves the daemon socket the same way ydotool does.
func ydotoolSocket() string {
	if s := os.Getenv("YDOTOOL_SOCKET"); s != "" {
		return s
	}
	if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" {
		return filepath.Join(dir, ".ydotool_socket")
	}
	return fmt.Sprintf("/run/user/%d/.ydotool_socket", os.Getuid())
}

func ydotoolReady() bool {
	if _, err := exec.LookPath("ydotool"); err != nil {
		return false
	}
	info, err := os.Stat(ydotoolSocket())
	return err == nil && info.Mode()&os.ModeSocket != 0
}

func openYdotool(shortcut Shortcut, keyDelay time.Duration) (*ydotoolInjector, error) {
	bin, err := exec.LookPath("ydotool")
	if err != nil {
		return nil, errNoYdotool(err)
	}
	socket := ydotoolSocket()
	info, err := os.Stat(socket)
	if err != nil {
		return nil, fmt.Errorf("ydotoold daemon is not running (socket %s not found)", socket)
	}
	if info.Mode()&os.ModeSocket == 0 {
		return nil, fmt.Errorf("%s is not a ydotoold socket", socket)
	}
	keys := append([]uint16(nil), shortcut.Keys...)
	return &ydotoolInjector{bin: bin, socket: socket, keys: keys, keyDelay: keyDelay}, nil
}

func (y *ydotoolInjector) Paste(ctx context.Context) error {
	delayMs := int(y.keyDelay / time.Millisecond)
	if delayMs < 1 {
		delayMs = 1
	}
	args := []string{"key", "--key-delay", strconv.Itoa(delayMs)}
	for _, code := range y.keys {
		args = append(args, fmt.Sprintf("%d:1", code))
	}
	for i := len(y.keys) - 1; i >= 0; i-- {
		args = append(args, fmt.Sprintf("%d:0", y.keys[i]))
	}
	return runCommand(ctx, y.bin, args, "YDOTOOL_SOCKET="+y.socket)
}

func (y *ydotoolInjector) Close() error { return nil }

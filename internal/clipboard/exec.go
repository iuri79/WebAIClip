package clipboard

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// commandTimeout limits clipboard operations so a stuck owner does not leave
// webaiclip hanging indefinitely.
const commandTimeout = 10 * time.Second

// runRead runs a command that only reads and exits (wl-paste, xclip -out).
func runRead(ctx context.Context, name string, args ...string) (stdout, stderr string, err error) {
	tctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()

	cmd := exec.CommandContext(tctx, name, args...)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err = cmd.Run()
	return outBuf.String(), errBuf.String(), err
}

// runForking runs a command that may fork into the background to keep serving
// the clipboard (wl-copy, xclip -in).
//
// stdout and stderr cannot be pipes: the child process would inherit the ends
// and Wait would block until the clipboard owner dies. Therefore we use
// temporary files (and /dev/null for stdout), which do not depend on EOF.
func runForking(ctx context.Context, name string, args []string, stdin []byte) error {
	tctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()

	inFile, err := os.CreateTemp("", "webaiclip-stdin-*")
	if err != nil {
		return fmt.Errorf("could not create temporary file: %w", err)
	}
	defer os.Remove(inFile.Name())
	defer inFile.Close()
	if _, err := inFile.Write(stdin); err != nil {
		return fmt.Errorf("could not prepare stdin for %s: %w", name, err)
	}
	if _, err := inFile.Seek(0, 0); err != nil {
		return fmt.Errorf("could not prepare stdin for %s: %w", name, err)
	}

	errFile, err := os.CreateTemp("", "webaiclip-stderr-*")
	if err != nil {
		return fmt.Errorf("could not create temporary file: %w", err)
	}
	defer os.Remove(errFile.Name())
	defer errFile.Close()

	cmd := exec.CommandContext(tctx, name, args...)
	cmd.Stdin = inFile
	cmd.Stdout = nil // /dev/null
	cmd.Stderr = errFile
	runErr := cmd.Run()
	if runErr == nil {
		return nil
	}

	detail := ""
	if b, rerr := os.ReadFile(errFile.Name()); rerr == nil {
		detail = strings.TrimSpace(string(b))
	}
	if detail != "" {
		return fmt.Errorf("%s: %w: %s", name, runErr, detail)
	}
	return fmt.Errorf("%s: %w", name, runErr)
}

//go:build linux

package input

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Constants from linux/uinput.h and linux/input-event-codes.h.
const (
	devUinput = "/dev/uinput"

	uiDevCreate  = 0x5501 // _IO(UINPUT_IOCTL_BASE, 1)
	uiDevDestroy = 0x5502 // _IO(UINPUT_IOCTL_BASE, 2)
	uiDevSetup   = 0x405c5503
	uiSetEvBit   = 0x40045564
	uiSetKeyBit  = 0x40045565

	evSyn     = 0x00
	evKey     = 0x01
	synReport = 0x00

	busUSB = 0x03
)

type inputID struct {
	Bustype uint16
	Vendor  uint16
	Product uint16
	Version uint16
}

type uinputSetup struct {
	ID           inputID
	Name         [80]byte
	FFEffectsMax uint32
}

// inputEvent mirrors struct input_event. On 64-bit architectures it is 24
// bytes; on 32-bit, 16. The layout is verified at runtime with unsafe.Sizeof
// and written directly from memory, respecting the platform's native alignment.
type inputEvent struct {
	Time  unix.Timeval
	Type  uint16
	Code  uint16
	Value int32
}

type uinputInjector struct {
	mu       sync.Mutex
	file     *os.File
	keys     []uint16
	keyDelay time.Duration
	closed   bool
}

func openUinput(shortcut Shortcut, settle, keyDelay time.Duration) (*uinputInjector, error) {
	fd, err := unix.Open(devUinput, unix.O_WRONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		switch {
		case errors.Is(err, unix.ENOENT):
			return nil, fmt.Errorf("%s does not exist; load the uinput module (modprobe uinput) or use ydotool", devUinput)
		case errors.Is(err, unix.EACCES), errors.Is(err, unix.EPERM):
			return nil, fmt.Errorf("no permission to open %s (%v); grant access via the input group/udev rule or use ydotool", devUinput, err)
		case errors.Is(err, unix.EBUSY):
			return nil, fmt.Errorf("%s is busy (%v)", devUinput, err)
		default:
			return nil, fmt.Errorf("could not open %s: %w", devUinput, err)
		}
	}
	f := os.NewFile(uintptr(fd), devUinput)
	cleanup := func() {
		_ = f.Close()
	}

	if err := unix.IoctlSetInt(fd, uiSetEvBit, evKey); err != nil {
		cleanup()
		return nil, fmt.Errorf("UI_SET_EVBIT(EV_KEY): %w", err)
	}
	if err := unix.IoctlSetInt(fd, uiSetEvBit, evSyn); err != nil {
		cleanup()
		return nil, fmt.Errorf("UI_SET_EVBIT(EV_SYN): %w", err)
	}
	seen := map[uint16]bool{}
	for _, code := range shortcut.Keys {
		if seen[code] {
			continue
		}
		seen[code] = true
		if err := unix.IoctlSetInt(fd, uiSetKeyBit, int(code)); err != nil {
			cleanup()
			return nil, fmt.Errorf("UI_SET_KEYBIT(%d): %w", code, err)
		}
	}

	var setup uinputSetup
	setup.ID = inputID{Bustype: busUSB, Vendor: 0x1d6b, Product: 0x0104, Version: 1}
	copy(setup.Name[:], "webaiclip virtual keyboard")
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, f.Fd(), uiDevSetup, uintptr(unsafe.Pointer(&setup)))
	runtime.KeepAlive(&setup)
	if errno != 0 {
		cleanup()
		return nil, fmt.Errorf("UI_DEV_SETUP: %w", errno)
	}

	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, f.Fd(), uiDevCreate, 0); errno != 0 {
		cleanup()
		return nil, fmt.Errorf("UI_DEV_CREATE: %w", errno)
	}

	keys := append([]uint16(nil), shortcut.Keys...)
	inj := &uinputInjector{file: f, keys: keys, keyDelay: keyDelay}

	// The desktop environment needs a moment to detect the new virtual
	// keyboard before events reach the focused window.
	if settle > 0 {
		time.Sleep(settle)
	}
	return inj, nil
}

func (u *uinputInjector) emit(typ, code uint16, value int32) error {
	ev := inputEvent{Type: typ, Code: code, Value: value}
	buf := unsafe.Slice((*byte)(unsafe.Pointer(&ev)), unsafe.Sizeof(ev))
	n, err := u.file.Write(buf)
	runtime.KeepAlive(&ev)
	if err != nil {
		return fmt.Errorf("write uinput event: %w", err)
	}
	if n != len(buf) {
		return fmt.Errorf("short write to uinput (%d of %d bytes)", n, len(buf))
	}
	return nil
}

func (u *uinputInjector) releaseAll() error {
	var firstErr error
	for i := len(u.keys) - 1; i >= 0; i-- {
		if err := u.emit(evKey, u.keys[i], 0); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if err := u.emit(evSyn, synReport, 0); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

func (u *uinputInjector) Paste(ctx context.Context) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.closed {
		return errors.New("uinput injector is already closed")
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// Presses all codes (modifiers + primary key) in the same report and then
	// releases them in reverse order, forming a single shortcut.
	for _, code := range u.keys {
		if err := u.emit(evKey, code, 1); err != nil {
			_ = u.releaseAll()
			return err
		}
	}
	if err := u.emit(evSyn, synReport, 0); err != nil {
		_ = u.releaseAll()
		return err
	}

	timer := time.NewTimer(u.keyDelay)
	select {
	case <-timer.C:
	case <-ctx.Done():
		timer.Stop()
		_ = u.releaseAll()
		return ctx.Err()
	}

	if err := u.releaseAll(); err != nil {
		return err
	}
	return nil
}

func (u *uinputInjector) Close() error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.closed {
		return nil
	}
	u.closed = true
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, u.file.Fd(), uiDevDestroy, 0)
	closeErr := u.file.Close()
	if errno != 0 {
		return fmt.Errorf("UI_DEV_DESTROY: %w", syscall.Errno(errno))
	}
	return closeErr
}

//go:build linux || darwin

package remotecmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode"

	"dockpipe/src/lib/infrastructure/nativekey"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

type terminalHardwareInteraction struct {
	file *os.File
}

func newTerminalHardwareInteraction() (*terminalHardwareInteraction, error) {
	file, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil || !term.IsTerminal(int(file.Fd())) {
		if file != nil {
			// The terminal is unusable; closing it is best-effort cleanup.
			_ = file.Close()
		}
		return nil, errors.New("native hardware-key interaction requires a terminal; use Dockpipe's GUI or run this command in a terminal")
	}
	return &terminalHardwareInteraction{file: file}, nil
}

func (t *terminalHardwareInteraction) Close() error {
	return t.file.Close()
}

func (t *terminalHardwareInteraction) Choose(ctx context.Context, options hardwareCeremonyOptions, devices []nativekey.Device) (int, []byte, error) {
	state, err := term.MakeRaw(int(t.file.Fd()))
	if err != nil {
		return 0, nil, err
	}
	defer term.Restore(int(t.file.Fd()), state)
	input := term.NewTerminal(&contextTerminalIO{ctx: ctx, file: t.file}, "")
	if _, err := fmt.Fprintf(input, "%s\n%s\n", safeTerminalHardwareText(options.Title), safeTerminalHardwareText(options.Details)); err != nil {
		return 0, nil, err
	}
	index := 0
	if len(devices) == 1 {
		if _, err := fmt.Fprintf(input, "Key: %s\n", safeTerminalHardwareText(devices[0].Name)); err != nil {
			return 0, nil, err
		}
	} else {
		for position, device := range devices {
			if _, err := fmt.Fprintf(input, "%d. %s\n", position+1, safeTerminalHardwareText(device.Name)); err != nil {
				return 0, nil, err
			}
		}
		input.SetPrompt("Choose key number (or Ctrl+C to cancel): ")
		selection, err := input.ReadLine()
		if err != nil {
			return 0, nil, err
		}
		number, err := strconv.Atoi(strings.TrimSpace(selection))
		if err != nil || number < 1 || number > len(devices) {
			return 0, nil, errors.New("invalid hardware-key selection; no key operation attempted")
		}
		index = number - 1
	}
	// ReadPassword suppresses echo and does not add the PIN to input history.
	pin, err := input.ReadPassword("Existing FIDO2 security-key PIN (hidden; unchanged): ")
	if err != nil {
		return 0, nil, err
	}
	return index, []byte(pin), nil
}

func (t *terminalHardwareInteraction) Touch() error {
	_, err := fmt.Fprintln(t.file, "Touch your physical security key.")
	return err
}

type contextTerminalIO struct {
	ctx  context.Context
	file *os.File
}

func (c *contextTerminalIO) Read(buffer []byte) (int, error) {
	descriptor := c.file.Fd()
	if descriptor > math.MaxInt32 {
		return 0, errors.New("terminal file descriptor exceeds the native poll range")
	}
	for {
		if err := c.ctx.Err(); err != nil {
			return 0, err
		}
		ready, err := waitForTerminalInput(int(descriptor))
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return 0, err
		}
		if !ready {
			continue
		}

		n, err := unix.Read(int(descriptor), buffer)
		if n == 0 && err == nil && len(buffer) != 0 {
			return 0, io.EOF
		}
		return n, err
	}
}

func waitForTerminalInput(descriptor int) (bool, error) {
	const interval = 100 * time.Millisecond

	if descriptor < 0 || descriptor > math.MaxInt32 {
		return false, errors.New("terminal file descriptor exceeds the native range")
	}

	if runtime.GOOS == "darwin" {
		// Darwin poll reports POLLNVAL for an open /dev/tty descriptor.
		if descriptor >= unix.FD_SETSIZE {
			return false, errors.New("terminal file descriptor exceeds the native select range")
		}

		var readable unix.FdSet
		readable.Set(descriptor)
		timeout := unix.NsecToTimeval(interval.Nanoseconds())
		n, err := unix.Select(descriptor+1, &readable, nil, nil, &timeout)
		return n > 0, err
	}

	poll := []unix.PollFd{{Fd: int32(descriptor), Events: unix.POLLIN}}
	n, err := unix.Poll(poll, int(interval.Milliseconds()))
	if err != nil || n == 0 {
		return false, err
	}
	if poll[0].Revents&unix.POLLIN == 0 {
		return false, io.EOF
	}
	return true, nil
}

func (c *contextTerminalIO) Write(buffer []byte) (int, error) {
	return c.file.Write(buffer)
}

func hardwareGUIInput(ctx context.Context) io.Reader {
	return &contextTerminalIO{ctx: ctx, file: os.Stdin}
}

func safeTerminalHardwareText(value string) string {
	return strings.Map(func(character rune) rune {
		if character != '\n' && (unicode.IsControl(character) || unicode.Is(unicode.Cf, character)) {
			return -1
		}
		return character
	}, value)
}

//go:build darwin || linux

package terminal

import (
	"os"
	"os/signal"
	"syscall"
	"unsafe"
)

type windowSize struct {
	Rows             uint16
	Columns          uint16
	HorizontalPixels uint16
	VerticalPixels   uint16
}

// enableRawMode delivers every key at once, unechoed and uninterpreted, so
// Ctrl+C arrives as a key. The returned function puts the terminal back.
func enableRawMode(terminal *os.File) (restore func(), err error) {
	var original syscall.Termios
	if err := control(terminal, readSettingsRequest, unsafe.Pointer(&original)); err != nil {
		return nil, err
	}

	modified := original
	modified.Lflag &^= syscall.ICANON | syscall.ECHO | syscall.ISIG | syscall.IEXTEN
	modified.Iflag &^= syscall.IXON | syscall.ICRNL | syscall.INLCR
	modified.Cc[syscall.VMIN] = 1
	modified.Cc[syscall.VTIME] = 0

	if err := control(terminal, writeSettingsRequest, unsafe.Pointer(&modified)); err != nil {
		return nil, err
	}

	return func() {
		_ = control(terminal, writeSettingsRequest, unsafe.Pointer(&original))
	}, nil
}

func terminalSize(terminal *os.File) (width int, height int, err error) {
	var size windowSize
	if err := control(terminal, syscall.TIOCGWINSZ, unsafe.Pointer(&size)); err != nil {
		return 0, 0, err
	}

	return int(size.Columns), int(size.Rows), nil
}

func notifyResize(resized chan<- os.Signal) {
	signal.Notify(resized, syscall.SIGWINCH)
}

func control(terminal *os.File, request uintptr, argument unsafe.Pointer) error {
	_, _, errorNumber := syscall.Syscall(syscall.SYS_IOCTL, terminal.Fd(), request, uintptr(argument))
	if errorNumber != 0 {
		return errorNumber
	}

	return nil
}

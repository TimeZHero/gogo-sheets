//go:build !darwin && !linux

package terminal

import (
	"errors"
	"os"
)

var errUnsupportedPlatform = errors.New("this platform is not supported yet")

func enableRawMode(terminal *os.File) (restore func(), err error) {
	return nil, errUnsupportedPlatform
}

func terminalSize(terminal *os.File) (width int, height int, err error) {
	return 0, 0, errUnsupportedPlatform
}

func notifyResize(resized chan<- os.Signal) {}

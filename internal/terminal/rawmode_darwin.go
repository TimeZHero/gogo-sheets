package terminal

import "syscall"

const (
	readSettingsRequest  = syscall.TIOCGETA
	writeSettingsRequest = syscall.TIOCSETA
)

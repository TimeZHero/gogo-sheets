package terminal

import "syscall"

const (
	readSettingsRequest  = syscall.TCGETS
	writeSettingsRequest = syscall.TCSETS
)

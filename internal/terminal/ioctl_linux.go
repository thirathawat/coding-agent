package terminal

import "golang.org/x/sys/unix"

const (
	getTermios           = unix.TCGETS
	setTermiosAndDiscard = unix.TCSETSF
)

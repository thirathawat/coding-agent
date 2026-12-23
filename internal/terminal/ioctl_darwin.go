package terminal

import "golang.org/x/sys/unix"

const (
	getTermios           = unix.TIOCGETA
	setTermiosAndDiscard = unix.TIOCSETAF
)

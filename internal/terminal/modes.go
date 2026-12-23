// Package terminal connects the agent with the person at the terminal.
package terminal

import (
	"os"

	"golang.org/x/sys/unix"
)

// modes are the settings of a terminal, such as whether it shows what the user types.
type modes struct{ termios unix.Termios }

func readModes(file *os.File) (modes, error) {
	termios, err := unix.IoctlGetTermios(int(file.Fd()), getTermios)
	if err != nil {
		return modes{}, err
	}
	return modes{*termios}, nil
}

// apply changes the modes of a terminal, and discards the input that nobody read yet.
func (m modes) apply(file *os.File) error {
	return unix.IoctlSetTermios(int(file.Fd()), setTermiosAndDiscard, &m.termios)
}

// raw returns the modes for a line editor: the terminal passes on each key at once, doesn't show it, and
// doesn't turn Control+C and similar keys into signals.
func (m modes) raw() modes {
	m.termios.Iflag &^= unix.ICRNL | unix.INLCR | unix.IGNCR | unix.IXON
	m.termios.Lflag &^= unix.ICANON | unix.ECHO | unix.ISIG | unix.IEXTEN
	m.termios.Cc[unix.VMIN] = 1
	m.termios.Cc[unix.VTIME] = 0
	return m
}

// size returns the number of columns and rows of a terminal, or 80 and 24 for what it doesn't say.
func size(file *os.File) (width, height int) {
	width, height = 80, 24
	size, err := unix.IoctlGetWinsize(int(file.Fd()), unix.TIOCGWINSZ)
	if err != nil {
		return width, height
	}
	if size.Col > 0 {
		width = int(size.Col)
	}
	if size.Row > 0 {
		height = int(size.Row)
	}
	return width, height
}

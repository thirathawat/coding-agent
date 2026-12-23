package ttytest

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

// unlock lets programs open the other side of a pseudo-terminal, and returns its path.
func unlock(control *os.File) (path string, err error) {
	if err := unix.IoctlSetPointerInt(int(control.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		return "", err
	}
	number, err := unix.IoctlGetInt(int(control.Fd()), unix.TIOCGPTN)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("/dev/pts/%d", number), nil
}

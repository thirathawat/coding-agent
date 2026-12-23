package ttytest

import (
	"bytes"
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// unlock lets programs open the other side of a pseudo-terminal, and returns its path.
func unlock(control *os.File) (path string, err error) {
	var name [128]byte // The size that TIOCPTYGNAME requires.
	for _, request := range []uintptr{unix.TIOCPTYGRANT, unix.TIOCPTYUNLK, unix.TIOCPTYGNAME} {
		if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, control.Fd(), request, uintptr(unsafe.Pointer(&name[0]))); errno != 0 {
			return "", errno
		}
	}
	return string(name[:bytes.IndexByte(name[:], 0)]), nil
}

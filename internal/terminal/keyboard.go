package terminal

import (
	"context"
	"errors"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// checkInterval is how long keyboard waits before it looks at its context again.
const checkInterval = 100 * time.Millisecond

// keyboard reads from a terminal until its context ends, which can't interrupt a read that already waits.
type keyboard struct {
	ctx   context.Context
	input *os.File
}

func (k keyboard) Read(data []byte) (int, error) {
	for {
		if err := k.ctx.Err(); err != nil {
			return 0, err
		}
		// On macOS, poll doesn't work with /dev/tty.
		var files unix.FdSet
		files.Set(int(k.input.Fd()))
		timeout := unix.NsecToTimeval(checkInterval.Nanoseconds())
		ready, err := unix.Select(int(k.input.Fd())+1, &files, nil, nil, &timeout)
		if err != nil && !errors.Is(err, unix.EINTR) {
			return 0, err
		}
		if ready > 0 {
			return k.input.Read(data)
		}
	}
}

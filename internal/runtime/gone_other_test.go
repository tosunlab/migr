//go:build !unix

package runtime

import (
	"os"
	"time"
)

// goneWait is how long gone waits on a process before reporting it still running.
const goneWait = 50 * time.Millisecond

// gone reports whether a process has ended: here, whether a wait on it returns at once, signal 0 being Unix's.
func gone(pid int) bool {
	process, err := os.FindProcess(pid)
	if err != nil {
		return true
	}

	ended := make(chan struct{})

	go func() {
		_, _ = process.Wait()
		close(ended)
	}()

	select {
	case <-ended:
		return true
	case <-time.After(goneWait):
		return false
	}
}

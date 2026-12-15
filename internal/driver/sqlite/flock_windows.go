//go:build windows

package sqlite

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// Windows has no advisory lock: LockFileEx is mandatory for the bytes it covers, so a lock over the
// record would stop every other handle reading who holds it, which a wait that gives up reports. The
// lock is on one sentinel byte far past anything the record reaches, which a lock may cover beyond
// the end of the file. Like flock it belongs to the handle, so a second session in this process is
// refused as another process is, and it is released when the handle closes or the process dies.

// sentinelHigh is the upper half of the sentinel byte's offset, 2^62: past any record, inside what an offset may be.
const sentinelHigh = 1 << 30

// stillActive is the exit code GetExitCodeProcess reports for a process that has not exited.
const stillActive = 259

// takeExclusive asks for the lock on the sentinel byte without waiting, reporting whether it was granted.
func takeExclusive(file *os.File) (bool, error) {
	err := windows.LockFileEx(windows.Handle(file.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, sentinel())
	if err == nil {
		return true, nil
	}

	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return false, nil
	}

	return false, err
}

// releaseExclusive gives the sentinel byte back, which closing the handle also does.
func releaseExclusive(file *os.File) error {
	return windows.UnlockFileEx(windows.Handle(file.Fd()), 0, 1, 0, sentinel())
}

// sentinel addresses the one byte every lock and unlock names.
func sentinel() *windows.Overlapped {
	return &windows.Overlapped{OffsetHigh: sentinelHigh}
}

// alive reports whether a process exists, reading one this process may not query as existing.
func alive(pid int) bool {
	if pid <= 0 || pid > int(^uint32(0)) {
		return false
	}

	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return errors.Is(err, windows.ERROR_ACCESS_DENIED)
	}

	defer func() { _ = windows.CloseHandle(process) }()

	var code uint32
	if err := windows.GetExitCodeProcess(process, &code); err != nil {
		return true
	}

	return code == stillActive
}

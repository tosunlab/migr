//go:build unix

package runtime

import "syscall"

// gone reports whether a process has ended, which is what signal 0 asks the kernel.
func gone(pid int) bool {
	return syscall.Kill(pid, 0) != nil
}

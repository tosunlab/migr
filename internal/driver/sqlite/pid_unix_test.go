//go:build unix

package sqlite

// protectedPID is a process that is always running and that this one may not signal: init or launchd, owned by root.
const protectedPID = 1

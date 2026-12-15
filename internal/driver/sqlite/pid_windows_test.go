//go:build windows

package sqlite

// protectedPID is a process that is always running and that this one may not open freely: the System process.
const protectedPID = 4

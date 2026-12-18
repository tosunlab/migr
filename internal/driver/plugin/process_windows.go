//go:build windows

package plugin

import (
	"os"
	"os/exec"
	"strings"
	"syscall"
)

// isExecutable reports whether a regular file can be run, which on Windows any readable file can be.
func isExecutable(os.FileInfo) bool {
	return true
}

// driverCandidates names the files a bare plugin name can be, trying the .exe Windows runs by name.
func driverCandidates(name string) []string {
	if strings.EqualFold(filepathExt(name), ".exe") {
		return []string{name}
	}

	return []string{name, name + ".exe"}
}

// filepathExt returns a name's extension, kept local so this file needs no path import beyond exec.
func filepathExt(name string) string {
	if i := strings.LastIndexAny(name, `.\/`); i >= 0 && name[i] == '.' {
		return name[i:]
	}

	return ""
}

// setProcessGroup starts the plugin in a new process group, so a Ctrl-Break to this console does not reach it.
func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}

// killGroup kills the plugin, Windows having no cheap process-group kill without a further dependency.
func killGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}

	return cmd.Process.Kill()
}

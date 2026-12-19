//go:build unix

package plugin

import (
	"os"
	"os/exec"
	"syscall"
)

// notExecutableHint is what to do about a plugin file Unix will not run.
const notExecutableHint = "build the plugin and make it executable (chmod +x)"

// isExecutable reports whether a file's mode carries an execute bit, which Unix requires to run it.
func isExecutable(info os.FileInfo) bool {
	return info.Mode().Perm()&0o111 != 0
}

// driverCandidates names the file a plugin name can be, which on Unix is the name itself.
func driverCandidates(name string) []string {
	return []string{name}
}

// setProcessGroup puts the plugin in a process group of its own, so killing the group reaches a helper it forked.
func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// killGroup kills the plugin's whole process group, so a helper it forked cannot outlive it.
func killGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}

	return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}

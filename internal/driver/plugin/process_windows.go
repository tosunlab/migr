//go:build windows

package plugin

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// notExecutableHint is what to do about a plugin file Windows will not run.
const notExecutableHint = "build the plugin as a .exe: Windows runs only a file whose extension PATHEXT lists"

// defaultPathExt is the extension list Windows uses when PATHEXT is unset.
const defaultPathExt = ".COM;.EXE;.BAT;.CMD"

// isExecutable reports whether Windows can run a file, which its extension alone decides.
func isExecutable(info os.FileInfo) bool {
	return runnableExt(filepath.Ext(info.Name()))
}

// runnableExt reports whether an extension is one PATHEXT lists, the only files exec starts on Windows.
func runnableExt(ext string) bool {
	pathExt := os.Getenv("PATHEXT")
	if pathExt == "" {
		pathExt = defaultPathExt
	}

	for _, known := range filepath.SplitList(pathExt) {
		if ext != "" && strings.EqualFold(ext, known) {
			return true
		}
	}

	return false
}

// driverCandidates names the files a plugin name can be, adding the .exe a name written without one means.
func driverCandidates(name string) []string {
	if runnableExt(filepath.Ext(name)) {
		return []string{name}
	}

	return []string{name, name + ".exe"}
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

package python

import (
	"errors"
	"fmt"
	"strings"

	"github.com/tosunlab/migr/internal/remedy"
)

// ErrNoToolchain marks a machine with no Python on PATH, which is the one thing this adapter needs.
var ErrNoToolchain = errors.New("no python was found on PATH")

// ErrOldToolchain marks a Python too old to run the SDK, which is a version rather than an absence.
var ErrOldToolchain = errors.New("this python is older than migr needs")

// ErrNoSDK marks a project whose interpreter cannot import migr, so there is no runtime to start.
var ErrNoSDK = errors.New("migr is not installed for this project's python")

// ErrBrokenVenv marks a project whose .venv names an interpreter that is not there to run.
var ErrBrokenVenv = errors.New("this project's .venv has no usable interpreter")

// notInstalled reports an interpreter that could not import migr, and how to install it on either OS.
func notInstalled(path, root string) error {
	return remedy.With(fmt.Errorf("%w: %s cannot import migr", ErrNoSDK, path),
		fmt.Sprintf("create a virtual environment in %s (python -m venv .venv) and pip install migr "+
			"into it (.venv/bin/pip on macOS and Linux, .venv\\Scripts\\pip on Windows), or install "+
			"migr for the python migr runs with", root))
}

// dangling reports a .venv whose interpreter is not there, so migr refuses rather than using PATH.
func dangling(root, path string, err error) error {
	return remedy.With(fmt.Errorf("%w: %s is %s, which is not there: %w", ErrBrokenVenv, root, path, err),
		fmt.Sprintf("recreate the virtual environment in %s (python -m venv .venv), or remove the "+
			"broken .venv so migr runs the python on PATH", root))
}

// tooOld reports a Python the SDK will not run on, naming what was found and what is needed.
func tooOld(path, reported string) error {
	return remedy.With(fmt.Errorf("%w: %s is python %s, and migr needs python %d.%d or newer",
		ErrOldToolchain, path, reported, minimumMajor, minimumMinor),
		fmt.Sprintf("install python %d.%d or newer, from python.org or a version manager, and put "+
			"it first on the PATH migr runs with, or create the project's .venv with it",
			minimumMajor, minimumMinor))
}

// unreadable reports a Python that answered something this adapter could not read as its probe.
func unreadable(path, reported string) error {
	return remedy.With(fmt.Errorf("%s answered %q, which carries no %s line", path, reported, marker),
		startupNoiseRemedy)
}

// noisy reports a Python whose stdout carried more than the marked line, which the protocol cannot survive.
func noisy(path, reported string) error {
	return remedy.With(fmt.Errorf("%s wrote more than the one %s line this adapter reads (%q): "+
		"anything on its stdout at startup reaches the protocol stream ahead of initialize", path,
		marker, reported), startupNoiseRemedy)
}

// startupNoiseRemedy names the three things that print at interpreter startup, since -c and -m run no
// PYTHONSTARTUP -- so that file is never the cause and naming it would send an operator nowhere.
const startupNoiseRemedy = "remove whatever a sitecustomize.py, a usercustomize.py, or a .pth file in " +
	"this interpreter's site-packages prints at startup, then run the command again"

// toolError reports a Python invocation that failed, naming what it answered rather than its status.
func toolError(path string, output string, err error) error {
	return fmt.Errorf("asking %s about this project: %w%s", path, err, indentOutput(output))
}

// indentOutput renders a tool's output beneath the failure, or nothing when it produced none.
func indentOutput(output string) string {
	trimmed := strings.TrimRight(output, "\n")
	if trimmed == "" {
		return ""
	}

	return ":\n  " + strings.ReplaceAll(trimmed, "\n", "\n  ")
}

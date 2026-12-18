package python

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	stdruntime "runtime"
	"strconv"
	"strings"

	"github.com/tosunlab/migr/internal/remedy"
)

// minimumMajor and minimumMinor are the floor migr's pyproject requires, which a test holds it to.
const (
	minimumMajor = 3
	minimumMinor = 11
)

// marker opens the one line of the probe's output this adapter reads, whatever else reached stdout.
const marker = "migr-python"

// probe is the script Python answers all of Command's questions with, written so it cannot raise.
//
// It catches the import rather than letting a missing package fail the process, so one run answers
// both whether migr is there and, when it is, where it came from -- which is what lets this package
// report an old interpreter before a missing install, as the Node adapter reports both from one probe.
var probe = fmt.Sprintf(`import sys
version = "%%d.%%d.%%d" %% sys.version_info[:3]
try:
    import migr
    import migr.version
    import os
    located = os.path.dirname(migr.__file__)
    installed = migr.version.VERSION
except Exception:
    located = ""
    installed = ""
sys.stdout.write("\t".join([%q, version, located, installed]) + "\n")
`, marker)

// version is one Python release, as it reports itself rather than as its command line spells it.
type version struct {
	// text is what Python answered, which a message about an old one names verbatim.
	text string
	// major is the first number the floor is compared against.
	major int
	// minor is the second number the floor is compared against, since the floor names a minor.
	minor int
}

// probed is what one Python answered: which interpreter it was, what it is, and where migr came from.
type probed struct {
	// path is the interpreter that answered, which is what a command starts.
	path string
	// version is the release it reported itself as.
	version version
	// packageDir is the directory migr was imported from, empty when it could not be imported.
	packageDir string
	// sdkVersion is the migr package's own VERSION, empty when migr could not be imported.
	sdkVersion string
}

// program is the interpreter this adapter looks for on PATH, which is python3 everywhere but Windows.
func program() string {
	if stdruntime.GOOS == "windows" {
		return "python"
	}

	return "python3"
}

// venvPython is the interpreter a project's own virtual environment holds, which Command prefers.
func venvPython(root string) string {
	if stdruntime.GOOS == "windows" {
		return filepath.Join(root, ".venv", "Scripts", "python.exe")
	}

	return filepath.Join(root, ".venv", "bin", "python")
}

// find resolves the interpreter on PATH without running anything, which is all Discover is allowed to do.
func find() (string, error) {
	path, err := exec.LookPath(program())
	if err != nil {
		return "", remedy.With(fmt.Errorf("%w: %w", ErrNoToolchain, err),
			fmt.Sprintf("install python %d.%d or newer and put it on the PATH migr runs with",
				minimumMajor, minimumMinor))
	}

	return path, nil
}

// interpreterIn returns the project's own .venv interpreter, else the one on PATH, refusing a broken .venv.
func interpreterIn(root string) (string, error) {
	venv := venvPython(root)

	switch _, err := os.Lstat(venv); {
	case err == nil:
		if _, err := os.Stat(venv); err != nil {
			return "", dangling(root, venv, err)
		}

		return venv, nil
	case os.IsNotExist(err):
		return find()
	default:
		return "", dangling(root, venv, err)
	}
}

// ask runs the one probe from a project root, since the interpreter and the import are relative to it.
func ask(ctx context.Context, root string) (probed, error) {
	path, err := interpreterIn(root)
	if err != nil {
		return probed{}, err
	}

	reported, err := run(ctx, path, root, "-c", probe)
	if err != nil {
		return probed{}, err
	}

	answered, err := marked(path, reported)
	if err != nil {
		return probed{}, err
	}

	found, err := versionOf(answered[0])
	if err != nil {
		return probed{}, fmt.Errorf("%s reported version %q: %w", path, answered[0], err)
	}

	return probed{path: path, version: found, packageDir: answered[1], sdkVersion: answered[2]}, nil
}

// supported reports whether this Python is new enough to run the SDK, naming the floor when it is not.
func (p probed) supported() error {
	v := p.version
	if v.major > minimumMajor || (v.major == minimumMajor && v.minor >= minimumMinor) {
		return nil
	}

	return tooOld(p.path, v.text)
}

// marked returns the probe's three fields, refusing any stdout that is more than the one marked line.
func marked(path, reported string) ([]string, error) {
	var content []string

	for _, line := range strings.Split(reported, "\n") {
		if trimmed := strings.TrimRight(line, "\r"); strings.TrimSpace(trimmed) != "" {
			content = append(content, trimmed)
		}
	}

	switch len(content) {
	case 0:
		return nil, unreadable(path, reported)
	case 1:
		fields := strings.Split(content[0], "\t")
		if len(fields) == 4 && fields[0] == marker {
			return fields[1:], nil
		}

		return nil, unreadable(path, reported)
	default:
		return nil, noisy(path, reported)
	}
}

// versionOf reads what Python reported itself as, which is a major and a minor it compares by number.
func versionOf(reported string) (version, error) {
	trimmed := strings.TrimSpace(reported)

	parts := strings.SplitN(trimmed, ".", 3)
	if len(parts) < 2 {
		return version{}, fmt.Errorf("%q is not a major.minor version", reported)
	}

	major, err := strconv.Atoi(parts[0])
	if err != nil {
		return version{}, fmt.Errorf("%q does not open with a release number", reported)
	}

	minor, err := strconv.Atoi(parts[1])
	if err != nil {
		return version{}, fmt.Errorf("%q has no minor release number", reported)
	}

	return version{text: trimmed, major: major, minor: minor}, nil
}

// run executes the interpreter once and returns its trimmed output, or what it failed with.
func run(ctx context.Context, path, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = dir

	var stdout, stderr bytes.Buffer

	cmd.Stdout, cmd.Stderr = &stdout, &stderr

	if err := cmd.Run(); err != nil {
		return "", toolError(path, stderr.String(), err)
	}

	return strings.TrimRight(stdout.String(), "\n"), nil
}

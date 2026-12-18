package python

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	stdruntime "runtime"
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/remedy"
	"github.com/tosunlab/migr/internal/runtime"
)

// The adapter and its probe, driven against a Python this test wrote.
//
// A fake interpreter is what makes the interesting cases reachable at all: this machine has one
// python and it is the right version with no migr installed, so an old release, a python that fails,
// a python whose stdout carries something else, and a project whose migr is importable are only
// testable by writing one. It is also what proves Discover opens no process, since a fake that exits
// non-zero must not bother it.

// answering renders a python that reports one version and imports migr from one directory.
func answering(version, packageDir, sdkVersion string) string {
	return fmt.Sprintf("#!/bin/sh\nprintf '%s\\t%s\\t%s\\t%s\\n'\n",
		marker, version, packageDir, sdkVersion)
}

// fake writes one python onto PATH and returns the path it was written to.
func fake(t *testing.T, script string) string {
	t.Helper()

	if stdruntime.GOOS == "windows" {
		t.Skip("this fake toolchain is a shell script, which Windows does not run")
	}

	dir := t.TempDir()
	path := filepath.Join(dir, program())

	write(t, path, script)

	if err := os.Chmod(path, 0o700); err != nil {
		t.Fatalf("making the fake python runnable: %v", err)
	}

	t.Setenv("PATH", dir)

	return path
}

// write puts one file where a test needs it, failing the test rather than the code under it.
func write(t *testing.T, path, content string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("making %s: %v", filepath.Dir(path), err)
	}

	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("writing %s: %v", path, err)
	}
}

// project is what a command is asked for, which every field of Check requires.
func project(root string) runtime.Project {
	return runtime.Project{
		Root:     root,
		Dir:      filepath.Join(root, "migrations"),
		Language: Name,
		Database: "default",
		Driver:   "postgres",
	}
}

func TestTheAdapterReportsTheLanguageItRuns(t *testing.T) {
	adapter, err := New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	if adapter.Name() != Name {
		t.Errorf("the adapter reports %q, want %q", adapter.Name(), Name)
	}
}

func TestDiscoverOpensNoProcess(t *testing.T) {
	fake(t, "#!/bin/sh\necho 'this python must not be run' >&2\nexit 1\n")

	adapter, _ := New()

	t.Log("Discover answers whether this machine can run the language at all, which a report may")
	t.Log("ask without paying for a probe. A python that fails when it is run is the only way to")
	t.Log("tell that apart from one that is merely there.")

	if err := adapter.Discover(t.Context()); err != nil {
		t.Errorf("Discover ran the toolchain it found: %v", err)
	}
}

func TestDiscoverSaysSoWhenThereIsNoPython(t *testing.T) {
	adapter, _ := New()

	t.Setenv("PATH", t.TempDir())

	if err := adapter.Discover(t.Context()); !errors.Is(err, ErrNoToolchain) {
		t.Errorf("Discover returned %v, want %v", err, ErrNoToolchain)
	}
}

func TestACommandIsRefusedForAProjectItCouldNotBeToldAbout(t *testing.T) {
	adapter, _ := New()

	if _, err := adapter.Command(t.Context(), runtime.Project{}); !errors.Is(err, runtime.ErrNoRoot) {
		t.Errorf("Command returned %v, want %v", err, runtime.ErrNoRoot)
	}
}

func TestACommandNamesTheInterpreterTheModuleAndTheProjectRoot(t *testing.T) {
	root := t.TempDir()
	path := fake(t, answering("3.11.4", "/srv/app/.venv/lib/python3.11/site-packages/migr", "1.0.0a0"))

	adapter, _ := New()

	built, err := adapter.Command(t.Context(), project(root))
	if err != nil {
		t.Fatalf("Command: %v", err)
	}

	if built.Path != path {
		t.Errorf("the command starts %q, want the python on PATH %q", built.Path, path)
	}

	if len(built.Args) != 3 || built.Args[0] != "-B" || built.Args[1] != "-m" || built.Args[2] != module {
		t.Log("The module is named to the interpreter rather than relying on argv, which §9 forbids")
		t.Log("a runtime from reading -- and -B is an interpreter flag it never sees in argv, which")
		t.Log("keeps the interpreter from writing __pycache__ into the migrations directory where the")
		t.Log("engine's own flat, strict discovery would then refuse it.")
		t.Errorf("the command carries %v, want [-B -m %s]", built.Args, module)
	}

	if built.Dir != root {
		t.Errorf("the runtime would start in %q, want the project root %q (§9)", built.Dir, root)
	}

	if built.Env != nil {
		t.Errorf("the command replaces the environment with %v, and §9 gives it the engine's own",
			built.Env)
	}
}

func TestCommandPrefersTheProjectsVirtualEnvironment(t *testing.T) {
	if stdruntime.GOOS == "windows" {
		t.Skip("this fake toolchain is a shell script, which Windows does not run")
	}

	root := t.TempDir()

	fake(t, answering("3.11.4", "/elsewhere/site-packages/migr", "1.0.0a0"))

	venv := venvPython(root)
	write(t, venv, answering("3.12.1", "/srv/app/.venv/site-packages/migr", "1.0.0a0"))

	if err := os.Chmod(venv, 0o700); err != nil {
		t.Fatalf("making the venv python runnable: %v", err)
	}

	adapter, _ := New()

	built, err := adapter.Command(t.Context(), project(root))
	if err != nil {
		t.Fatalf("Command: %v", err)
	}

	t.Log("pip install migr put the package in the project's own .venv, so that is the interpreter")
	t.Log("that can import it -- the one on PATH often cannot.")

	if built.Path != venv {
		t.Errorf("the command starts %q, want the project's venv python %q", built.Path, venv)
	}
}

func TestAnOldPythonIsReportedBeforeAMissingSDK(t *testing.T) {
	root := t.TempDir()
	fake(t, answering("3.9.18", "", ""))

	adapter, _ := New()

	t.Log("A python old enough to matter may not import a package written for a newer one, so the")
	t.Log("probe comes back with no package directory. Reporting that first would send an operator")
	t.Log("to pip install for a problem pip cannot fix.")

	_, err := adapter.Command(t.Context(), project(root))
	if !errors.Is(err, ErrOldToolchain) {
		t.Errorf("Command returned %v, want %v", err, ErrOldToolchain)
	}
}

func TestAProjectWithNoSDKIsToldHowToInstallOne(t *testing.T) {
	root := t.TempDir()
	fake(t, answering("3.11.4", "", ""))

	adapter, _ := New()

	_, err := adapter.Command(t.Context(), project(root))
	if !errors.Is(err, ErrNoSDK) {
		t.Fatalf("Command returned %v, want %v", err, ErrNoSDK)
	}

	t.Log("The remedy is actionable on both operating systems, since the adapter runs on whichever")
	t.Log("one the engine does: it names the POSIX .venv/bin/pip and the Windows .venv\\Scripts\\pip.")

	for _, want := range []string{root, "venv", ".venv/bin/pip", `.venv\Scripts\pip`} {
		if !strings.Contains(err.Error()+"\n"+remedy.Of(err), want) {
			t.Errorf("the refusal does not name %q: %v", want, err)
		}
	}
}

func TestTheProbeReadsTheVersionAndWhereMigrCameFrom(t *testing.T) {
	path := fake(t, answering("3.12.1", "/srv/app/.venv/site-packages/migr", "1.0.0a0"))

	found, err := ask(t.Context(), t.TempDir())
	if err != nil {
		t.Fatalf("ask: %v", err)
	}

	if found.path != path {
		t.Errorf("the probe ran %q, want the python on PATH %q", found.path, path)
	}

	if found.version.text != "3.12.1" || found.version.major != 3 || found.version.minor != 12 {
		t.Errorf("read version %+v", found.version)
	}

	if found.packageDir != "/srv/app/.venv/site-packages/migr" {
		t.Errorf("read package directory %q", found.packageDir)
	}

	if found.sdkVersion != "1.0.0a0" {
		t.Errorf("read sdk version %q", found.sdkVersion)
	}

	if err := found.supported(); err != nil {
		t.Errorf("supported: %v", err)
	}
}

func TestStdoutCarryingMoreThanTheMarkedLineIsRefused(t *testing.T) {
	fake(t, "#!/bin/sh\necho 'hello from a printing sitecustomize'\n"+
		strings.TrimPrefix(answering("3.11.4", "/srv/app/migr", "1.0.0a0"), "#!/bin/sh\n"))

	t.Log("The marked line reads fine, but anything the interpreter prints at startup reaches the")
	t.Log("runtime's protocol stream ahead of initialize -- so a probe that read past the noise")
	t.Log("would pass an interpreter no run could survive. It is refused, naming what prints.")

	_, err := ask(t.Context(), t.TempDir())
	if err == nil {
		t.Fatal("a python whose stdout carried a startup print was accepted")
	}

	for _, want := range []string{marker, "sitecustomize", ".pth"} {
		if !strings.Contains(err.Error()+"\n"+remedy.Of(err), want) {
			t.Errorf("the refusal does not name %q: %v", want, err)
		}
	}
}

func TestAPythonWhoseOutputCarriesNoProbeIsReported(t *testing.T) {
	path := fake(t, "#!/bin/sh\necho 'hello'\n")

	_, err := ask(t.Context(), t.TempDir())
	if err == nil {
		t.Fatal("a python that answered nothing this adapter can read was accepted")
	}

	t.Log("The remedy names sitecustomize, usercustomize and .pth, not PYTHONSTARTUP -- which does")
	t.Log("not run under -c or -m, so naming it would send an operator nowhere.")

	for _, want := range []string{path, marker} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the failure does not name %q: %v", want, err)
		}
	}

	if next := remedy.Of(err); !strings.Contains(next, "sitecustomize") || strings.Contains(next, "PYTHONSTARTUP") {
		t.Errorf("the remedy is %q, want it to name sitecustomize and not PYTHONSTARTUP", next)
	}
}

func TestAVenvWithADanglingInterpreterIsRefusedRatherThanFallingBackToPath(t *testing.T) {
	if stdruntime.GOOS == "windows" {
		t.Skip("this fake toolchain is a shell script, which Windows does not run")
	}

	root := t.TempDir()

	fake(t, answering("3.11.4", "/srv/app/migr", "1.0.0a0"))

	venv := venvPython(root)
	if err := os.MkdirAll(filepath.Dir(venv), 0o750); err != nil {
		t.Fatalf("making the venv bin directory: %v", err)
	}

	if err := os.Symlink(filepath.Join(root, "python-that-was-deleted"), venv); err != nil {
		t.Fatalf("staging the dangling interpreter: %v", err)
	}

	adapter, _ := New()

	t.Log("The operator built a .venv on purpose, so running whatever python is on PATH would import")
	t.Log("a different migr than the one they installed. A broken .venv is refused, not fallen back on.")

	_, err := adapter.Command(t.Context(), project(root))
	if !errors.Is(err, ErrBrokenVenv) {
		t.Errorf("Command returned %v, want %v", err, ErrBrokenVenv)
	}
}

func TestAPythonThatFailsIsReportedWithWhatItSaid(t *testing.T) {
	fake(t, "#!/bin/sh\necho 'something broke' >&2\nexit 7\n")

	_, err := ask(t.Context(), t.TempDir())
	if err == nil {
		t.Fatal("a python that exited 7 was accepted")
	}

	if !strings.Contains(err.Error(), "something broke") {
		t.Errorf("the failure does not carry what python said: %v", err)
	}
}

func TestAVersionBelowTheFloorIsRefusedNamingWhatToInstall(t *testing.T) {
	path := fake(t, answering("3.9.18", "/srv/app/migr", "1.0.0a0"))

	found, err := ask(t.Context(), t.TempDir())
	if err != nil {
		t.Fatalf("ask: %v", err)
	}

	err = found.supported()
	if !errors.Is(err, ErrOldToolchain) {
		t.Fatalf("supported returned %v, want %v", err, ErrOldToolchain)
	}

	for _, want := range []string{path, "3.9.18", "3.11", "python.org"} {
		if !strings.Contains(err.Error()+"\n"+remedy.Of(err), want) {
			t.Errorf("the refusal does not name %q, so it is not actionable: %v", want, err)
		}
	}
}

func TestAVersionIsComparedByMajorThenMinor(t *testing.T) {
	for _, reported := range []string{"3.11.0", "3.12.4", "3.14.0", "4.0.0"} {
		found, err := versionOf(reported)
		if err != nil {
			t.Fatalf("versionOf(%q): %v", reported, err)
		}

		if err := (probed{version: found}).supported(); err != nil {
			t.Errorf("python %s was refused: %v", reported, err)
		}
	}

	t.Log("A minor-blind comparison would accept 3.9, and a string comparison would accept it too")
	t.Log("since \"9\" sorts above \"11\".")

	for _, reported := range []string{"2.7.18", "3.9.18", "3.10.14"} {
		found, err := versionOf(reported)
		if err != nil {
			t.Fatalf("versionOf(%q): %v", reported, err)
		}

		if err := (probed{version: found}).supported(); !errors.Is(err, ErrOldToolchain) {
			t.Errorf("python %s was accepted", reported)
		}
	}
}

func TestSomethingThatIsNotAVersionIsNotReadAsOne(t *testing.T) {
	for _, reported := range []string{"", "python", "3", "x.y.z", ".11"} {
		if _, err := versionOf(reported); err == nil {
			t.Errorf("versionOf(%q) read a version", reported)
		}
	}
}

func TestTheVersionFloorMatchesWhatTheSDKRequires(t *testing.T) {
	pyproject := filepath.Join("..", "..", "..", "sdk", "python", "pyproject.toml")

	read, err := os.ReadFile(pyproject)
	if err != nil {
		t.Skipf("the SDK's pyproject.toml is not written yet, so there is nothing to hold to: %v", err)
	}

	want := fmt.Sprintf(">=%d.%d", minimumMajor, minimumMinor)

	if !strings.Contains(string(read), want) {
		t.Log("Two statements of one requirement: pyproject's requires-python and the floor here.")
		t.Log("Whichever of them moved, the other has to move with it.")
		t.Errorf("the SDK's pyproject.toml does not require python %q", want)
	}
}

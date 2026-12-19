//go:build conformance

package python

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/runtime"
	conformance "github.com/tosunlab/migr/test/conformance/runtime"

	"github.com/tosunlab/migr/internal/selfexec"
)

// The Python SDK held to the fixtures no language owns.
//
// This lives here rather than in the suite's own package because depguard permits only cmd/migr to
// name a concrete runtime -- the same reason internal/runtime/node carries TypeScript's run.
//
// Neither SDK is compared to the other. Both are compared to the manifests, whose own bytes are
// already held to being exactly what ir.Marshal emits, so a fixture edited to suit one language
// fails the other.
//
// It is behind the conformance tag because a Python with migr on its path is a toolchain make test
// may not have, and under that tag a missing one is a failure rather than a skip: asking for this
// run is a statement that the toolchain is present, and a green run that proved nothing is worse than
// a red one. The package's untagged tests keep their announced skips.

func TestThePythonSDKPassesTheRuntimeConformanceSuite(t *testing.T) {
	adapter, err := New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	conformance.Suite{Runtime: adapter, Project: project(conformanceProject(t))}.Run(t)

	t.Log("Three languages, one set of fixtures, byte for byte: this is the mechanical proof of the")
	t.Log("claim that a migration's meaning is independent of the language it was written in.")
}

func TestThePythonSDKEmitsTheDeclaredSchema(t *testing.T) {
	adapter, err := New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	root := declaredProject(t)

	conformance.Suite{Runtime: adapter, Project: runtime.Project{
		Root: root, Dir: filepath.Join(root, "schema"),
		Language: Name, Database: "default", Driver: "postgres",
	}}.RunDeclared(t)

	t.Log("The declared schema is a directory of declarations the loader runs in filename order,")
	t.Log("and every operation it emits is held byte for byte against the same neutral manifest.")
}

// declaredProject writes the declared-schema sources into a project this repository's own SDK can run.
func declaredProject(t *testing.T) string {
	t.Helper()

	demandToolchain(t)

	root := t.TempDir()

	linked(t, root)

	if err := os.MkdirAll(filepath.Join(root, "schema"), 0o750); err != nil {
		t.Fatalf("making the schema directory: %v", err)
	}

	writeDeclaredSources(t, filepath.Join(root, "schema"))

	return root
}

// writeDeclaredSources copies every declaration's Python expression into the schema directory.
func writeDeclaredSources(t *testing.T, dir string) {
	t.Helper()

	sources, err := conformance.DeclaredSources(Name)
	if err != nil {
		t.Fatalf("opening the %s declared-schema sources: %v", Name, err)
	}

	entries, err := fs.ReadDir(sources, ".")
	if err != nil {
		t.Fatalf("reading the %s declared-schema sources: %v", Name, err)
	}

	if len(entries) == 0 {
		t.Fatalf("the %s declared-schema sources are empty, so this run would prove nothing", Name)
	}

	for _, entry := range entries {
		content, err := fs.ReadFile(sources, entry.Name())
		if err != nil {
			t.Fatalf("reading %s: %v", entry.Name(), err)
		}

		write(t, filepath.Join(dir, entry.Name()), string(content))
	}
}

func TestAMachineThatCannotRunTheSuiteFailsRatherThanSkipping(t *testing.T) {
	if os.Getenv(reexec) != "" {
		t.Skip("this is the child, which must not recurse")
	}

	run := exec.Command(os.Args[0], "-test.run=^"+suiteTest+"$", "-test.v")
	run.Env = selfexec.Environ("PATH="+t.TempDir(), reexec+"=1")

	said, err := run.CombinedOutput()

	t.Log("Whether the suite fails or skips is only observable on a machine that cannot run it, so")
	t.Log("this test makes one: the same binary, re-executed with nothing on PATH.")

	if err == nil {
		t.Errorf("the suite passed with no python on PATH:\n%s", said)
	}

	if !strings.Contains(string(said), "this suite cannot run") {
		t.Errorf("the failure does not say why:\n%s", said)
	}

	if strings.Contains(string(said), "SKIP") {
		t.Errorf("the suite skipped, and asking for this run is a statement that python is there:\n%s",
			said)
	}
}

// reexec names the variable the child reads, so the re-executed binary runs the suite and not this.
const reexec = "MIGR_CONFORMANCE_CHILD"

// suiteTest names the one test the child is asked for, which is the run this policy governs.
const suiteTest = "TestThePythonSDKPassesTheRuntimeConformanceSuite"

// conformanceProject writes the fixture set into a project this repository's own SDK can run.
func conformanceProject(t *testing.T) string {
	t.Helper()

	demandToolchain(t)

	root := t.TempDir()

	linked(t, root)

	if err := os.MkdirAll(filepath.Join(root, "migrations"), 0o750); err != nil {
		t.Fatalf("making the migrations directory: %v", err)
	}

	writeSources(t, filepath.Join(root, "migrations"))

	return root
}

// demandToolchain fails rather than skips, since running this suite at all is asking for the toolchain.
func demandToolchain(t *testing.T) {
	t.Helper()

	if missing := missingToolchain(); missing != "" {
		t.Fatalf("this suite cannot run: %s", missing)
	}
}

// missingToolchain reports which half of the toolchain is absent, and nothing when both are there.
func missingToolchain() string {
	if _, err := exec.LookPath(program()); err != nil {
		return fmt.Sprintf("no %s on PATH, which this adapter's own run needs: %v", program(), err)
	}

	if _, err := os.Stat(sdkSrc()); err != nil {
		return fmt.Sprintf("%s is not present, so there is nothing to put on the path: run the "+
			"python SDK's own checks first", sdkSrc())
	}

	return ""
}

// sdkSrc is this repository's own migr package source, which stands in for an installed one.
func sdkSrc() string {
	return filepath.Join("..", "..", "..", "sdk", "python", "src")
}

// linked creates a virtual environment whose path carries this repository's own migr package.
func linked(t *testing.T, root string) {
	t.Helper()

	venvDir := filepath.Join(root, ".venv")

	create := exec.Command(program(), "-m", "venv", "--without-pip", venvDir)
	if out, err := create.CombinedOutput(); err != nil {
		t.Fatalf("creating the venv: %v\n%s", err, out)
	}

	interpreter := venvPython(root)

	located, err := exec.Command(interpreter, "-c",
		"import sysconfig; print(sysconfig.get_path('purelib'))").Output()
	if err != nil {
		t.Fatalf("asking the venv where its site-packages are: %v", err)
	}

	purelib := strings.TrimSpace(string(located))

	src, err := filepath.Abs(sdkSrc())
	if err != nil {
		t.Fatalf("resolving the SDK source: %v", err)
	}

	write(t, filepath.Join(purelib, "migr.pth"), src+"\n")
}

// writeSources copies every fixture's Python expression into the project's migrations directory.
func writeSources(t *testing.T, dir string) {
	t.Helper()

	sources, err := conformance.Sources(Name)
	if err != nil {
		t.Fatalf("opening the %s fixtures: %v", Name, err)
	}

	entries, err := fs.ReadDir(sources, ".")
	if err != nil {
		t.Fatalf("reading the %s fixtures: %v", Name, err)
	}

	if len(entries) == 0 {
		t.Fatalf("the %s fixtures are empty, so this run would prove nothing", Name)
	}

	for _, entry := range entries {
		content, err := fs.ReadFile(sources, entry.Name())
		if err != nil {
			t.Fatalf("reading %s: %v", entry.Name(), err)
		}

		write(t, filepath.Join(dir, entry.Name()), string(content))
	}
}

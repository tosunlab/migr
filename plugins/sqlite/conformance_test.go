package sqlite

import (
	"os/exec"
	"path/filepath"
	stdruntime "runtime"
	"testing"

	"github.com/tosunlab/migr/test/conformance/plugin"
)

// This is the proof that the SQLite plugin, built and loaded as a real subprocess, behaves exactly
// as the in-tree driver does: it runs migr's shared driver conformance suite unmodified over the
// wire, through the public test/conformance/plugin harness a third-party driver author uses.
//
// It is untagged for the same reason internal/driver/sqlite's suite is: SQLite needs no daemon, only
// a `go build` and a t.TempDir(), so the whole subprocess round trip belongs in `make check`.

// memory is the connection string for a database that lives in the connection that opened it.
const memory = ":memory:"

func TestTheDriverConformanceSuitePassesOverTheSubprocess(t *testing.T) {
	plugin.Driver(t, plugin.Plugin{Binary: buildBinary(t), DSN: memory})

	t.Log("Every call the suite makes crosses a process boundary as JSON-RPC and comes back. The")
	t.Log("suite is unmodified, so a verdict, snapshot, or error that did not survive the wire fails")
	t.Log("here and nowhere else.")
}

// buildBinary compiles cmd/migr-driver-sqlite into a temp dir and returns its path as a migr.yaml writes it, without .exe.
func buildBinary(t *testing.T) string {
	t.Helper()

	bin := filepath.Join(t.TempDir(), "migr-driver-sqlite")

	cmd := exec.CommandContext(t.Context(), "go", "build", "-o", bin+exeSuffix(), "./cmd/migr-driver-sqlite")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building the SQLite plugin:\n%s\n%v", out, err)
	}

	return bin
}

// exeSuffix is the suffix a binary needs for the host to run it, which only Windows requires.
func exeSuffix() string {
	if stdruntime.GOOS == "windows" {
		return ".exe"
	}

	return ""
}

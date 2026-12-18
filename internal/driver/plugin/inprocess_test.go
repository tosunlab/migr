package plugin

import (
	"context"
	"io"
	"testing"

	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/driver/serve"
	"github.com/tosunlab/migr/internal/driver/sqlite"
	conformance "github.com/tosunlab/migr/test/conformance/driver"
)

// memory is the DSN opening a fresh in-memory SQLite database on one pinned connection.
const memory = ":memory:"

// inProcess wires a proxy to a fresh serve loop over pipes per dial, so a restart works as a subprocess's would.
func inProcess(t *testing.T, newDriver driver.Constructor, opts driver.Options) *proxy {
	t.Helper()

	p := newProxy(opts, "in-process")
	p.dial = func(context.Context) (*transport, error) { return dialInProcess(newDriver), nil }

	t.Cleanup(func() { _ = p.Close(context.Background()) })

	return p
}

// dialInProcess starts one serve loop over a fresh pipe pair and returns the transport reaching it.
func dialInProcess(newDriver driver.Constructor) *transport {
	pluginReads, hostWrites := io.Pipe()
	hostReads, pluginWrites := io.Pipe()

	serveCtx, cancelServe := context.WithCancel(context.Background())
	done := make(chan struct{})

	go func() {
		defer close(done)

		_ = serve.Serve(serveCtx, pluginReads, pluginWrites, newDriver)
	}()

	stop := func() error {
		cancelServe()
		_ = hostWrites.Close()
		_ = pluginWrites.Close()
		_ = hostReads.Close()
		_ = pluginReads.Close()
		<-done

		return nil
	}

	return &transport{reader: hostReads, writer: hostWrites, stop: stop}
}

func TestTheConformanceSuitePassesOverAPipeToTheInTreeSQLiteDriver(t *testing.T) {
	p := inProcess(t, sqlite.New, driver.Options{})

	conn, err := p.Open(context.Background(), memory)
	if err != nil {
		t.Fatalf("opening a session through the proxy: %v", err)
	}

	t.Cleanup(func() { _ = conn.Close(context.Background()) })

	conformance.Suite{Driver: p, Conn: conn}.Run(t)

	t.Log("The proxy talks to serve over an io.Pipe rather than a subprocess, so this is the whole")
	t.Log("codec and both halves of the protocol held to the same contract a real driver is, with")
	t.Log("no Docker and no second process.")
}

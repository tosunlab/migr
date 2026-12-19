// Package plugin runs migr's driver and zero-downtime conformance suites against an external driver
// plugin, over the real subprocess, exactly as the in-tree drivers are proved.
//
// It is the entry point for a plugin author. Build your plugin binary, then from your module's test:
//
//	func TestConformance(t *testing.T) {
//		plugin.Driver(t, plugin.Plugin{Binary: built, DSN: ":memory:"})
//	}
//
//	//go:build zerodowntime
//	func TestZeroDowntime(t *testing.T) {
//		plugin.ZeroDowntime(t, plugin.Plugin{Binary: built, DSN: path},
//			plugin.ZeroDowntimeOptions{Load: myLoad, Prefix: "zd"})
//	}
//
// Its API takes plain values and zerodowntime.Load (itself plain-typed); the proxy and the engine's
// own types never cross it. See plugins/sqlite in the migr repository for a complete example.
package plugin

import (
	"context"
	"testing"

	"github.com/tosunlab/migr/internal/capture"
	"github.com/tosunlab/migr/internal/driver"
	proxy "github.com/tosunlab/migr/internal/driver/plugin"
	conformance "github.com/tosunlab/migr/test/conformance/driver"
	"github.com/tosunlab/migr/test/conformance/zerodowntime"
)

// Plugin locates a built plugin binary and the database the suites run against.
type Plugin struct {
	// Binary is the path to the built plugin binary, or a bare name resolved on MIGR_DRIVER_PATH then PATH.
	Binary string
	// Args are the extra arguments the binary is started with.
	Args []string
	// DSN is the data source the suites open, as it appears in migr.yaml.
	DSN string
	// Schema is the namespace migrations target, where the engine has one.
	Schema string
	// HistoryTable is where the driver suite records its runs; the zero-downtime suite names its own.
	HistoryTable string
	// SeedTable is where seeds are recorded, on the same session and under the same lock.
	SeedTable string
	// Dir is the working directory the plugin subprocess starts in, migr.yaml's own.
	Dir string
}

// ZeroDowntimeOptions are the zero-downtime suite's knobs a plugin author fills, Load spelled for the engine.
type ZeroDowntimeOptions struct {
	// Load is every statement a client sends, spelled for the engine under test.
	Load zerodowntime.Load
	// Prefix keeps this run's tables apart from every other suite's, and must be short.
	Prefix string
	// Extension is one the engine installs at its default version, for the extension cases; empty where it has none.
	Extension string
	// ShadowOnly runs the shadow-table cases alone, for a server there only for its change stream.
	ShadowOnly bool
	// Capture wires the plugin's change stream into the shadow cases; leave false where the engine has none.
	Capture bool
}

// Driver runs the driver conformance suite against the plugin over its subprocess.
func Driver(t *testing.T, p Plugin) {
	t.Helper()

	d := newDriver(t, p, p.HistoryTable)
	conformance.Suite{Driver: d, Conn: open(t, d, p.DSN)}.Run(t)
}

// ZeroDowntime runs the zero-downtime conformance suite against the plugin over its subprocess.
func ZeroDowntime(t *testing.T, p Plugin, opts ZeroDowntimeOptions) {
	t.Helper()

	d := newDriver(t, p, p.HistoryTable)

	suite := zerodowntime.Suite{
		Driver:     d,
		Load:       opts.Load,
		Prefix:     opts.Prefix,
		Extension:  opts.Extension,
		ShadowOnly: opts.ShadowOnly,
		Open: func(t *testing.T, historyTable string) driver.Conn {
			t.Helper()

			return open(t, newDriver(t, p, historyTable), p.DSN)
		},
	}

	if opts.Capture {
		suite.Capture = func(ctx context.Context, req capture.Request) (capture.Stream, error) {
			return d.Capture(ctx, p.DSN, req)
		}
	}

	suite.Run(t)
}

// newDriver builds the host proxy over the plugin binary, recording its runs in the given table, and stops its process when the test ends.
func newDriver(t *testing.T, p Plugin, historyTable string) driver.Driver {
	t.Helper()

	d, err := proxy.New(driver.Options{
		Plugin:       p.Binary,
		PluginArgs:   p.Args,
		Schema:       p.Schema,
		HistoryTable: historyTable,
		SeedTable:    p.SeedTable,
		Dir:          p.Dir,
	})
	if err != nil {
		t.Fatalf("building the plugin proxy: %v", err)
	}

	t.Cleanup(func() {
		closer, ok := d.(interface{ Close(context.Context) error })
		if !ok {
			t.Fatalf("the plugin proxy %T cannot be closed", d)
		}

		if err := closer.Close(context.WithoutCancel(t.Context())); err != nil {
			t.Errorf("stopping the plugin: %v", err)
		}
	})

	return d
}

// open connects a session through the proxy, closing it when the test ends.
func open(t *testing.T, d driver.Driver, dsn string) driver.Conn {
	t.Helper()

	conn, err := d.Open(t.Context(), dsn)
	if err != nil {
		t.Fatalf("Open(%q): %v", dsn, err)
	}

	t.Cleanup(func() { _ = conn.Close(context.WithoutCancel(t.Context())) })

	return conn
}

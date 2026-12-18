package serve

import (
	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/history"
)

// driverInterfaces names the optional driver-level interfaces the real driver implements, in a fixed order.
func driverInterfaces(d driver.Driver) []string {
	var names []string

	if _, ok := d.(driver.Lexer); ok {
		names = append(names, "Lexer")
	}

	if _, ok := d.(driver.Scratcher); ok {
		names = append(names, "Scratcher")
	}

	if _, ok := d.(driver.ChunkCompiler); ok {
		names = append(names, "ChunkCompiler")
	}

	return names
}

// connInterfaces names the optional session-level interfaces the real session implements, in a fixed order.
func connInterfaces(c driver.Conn) []string {
	var names []string

	for _, probe := range connProbes {
		if probe.has(c) {
			names = append(names, probe.name)
		}
	}

	return names
}

// connProbe pairs an optional session interface's name with a test of whether a session implements it.
type connProbe struct {
	// name is the interface's unqualified Go name, as a Declarer answers it.
	name string
	// has reports whether a session implements the interface.
	has func(driver.Conn) bool
}

// connProbes tests every optional session interface, in the order Open reports them.
var connProbes = []connProbe{
	{"Expander", func(c driver.Conn) bool { _, ok := c.(driver.Expander); return ok }},
	{"Assessor", func(c driver.Conn) bool { _, ok := c.(driver.Assessor); return ok }},
	{"Rewriter", func(c driver.Conn) bool { _, ok := c.(driver.Rewriter); return ok }},
	{"Chunker", func(c driver.Conn) bool { _, ok := c.(driver.Chunker); return ok }},
	{"Repairer", func(c driver.Conn) bool { _, ok := c.(driver.Repairer); return ok }},
	{"InvalidIndexReader", func(c driver.Conn) bool { _, ok := c.(driver.InvalidIndexReader); return ok }},
	{"Sizer", func(c driver.Conn) bool { _, ok := c.(driver.Sizer); return ok }},
	{"LagReader", func(c driver.Conn) bool { _, ok := c.(driver.LagReader); return ok }},
	{"CaptureKeeper", func(c driver.Conn) bool { _, ok := c.(driver.CaptureKeeper); return ok }},
	{"Shadower", func(c driver.Conn) bool { _, ok := c.(driver.Shadower); return ok }},
	{"Cataloged", func(c driver.Conn) bool { _, ok := c.(driver.Cataloged); return ok }},
}

// storeInterfaces names the optional interfaces one history store implements, in a fixed order.
func storeInterfaces(store history.Store) []string {
	if store == nil {
		return nil
	}

	var names []string

	if _, ok := store.(history.Checkpointer); ok {
		names = append(names, "Checkpointer")
	}

	if _, ok := store.(history.Releaser); ok {
		names = append(names, "Releaser")
	}

	if _, ok := store.(history.Shadows); ok {
		names = append(names, "Shadows")
	}

	return names
}

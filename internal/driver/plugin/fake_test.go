package plugin

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/tosunlab/migr/internal/capability"
	"github.com/tosunlab/migr/internal/capture"
	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/driver/serve"
	"github.com/tosunlab/migr/internal/driver/wire"
	"github.com/tosunlab/migr/internal/history"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

// fakeDriver is a driver the tests control, so a proxy can be held to behavior a real driver cannot script.
type fakeDriver struct {
	// onExec, where set, is what every Exec runs instead of succeeding, for blocking and cancellation.
	onExec func(ctx context.Context) error
	// compileBlock, where set, is a channel every Compile blocks on, for a plugin that hangs mid-call.
	compileBlock chan struct{}
	// mu guards the session this driver last opened, which a test inspects after the fact.
	mu sync.Mutex
	// conn is the session the driver last opened.
	conn *fakeConn
}

// Name reports the fake driver's name.
func (*fakeDriver) Name() string { return "fake" }

// Compile turns one operation into a single statement naming its kind, blocking first where a test asks.
func (d *fakeDriver) Compile(op ir.Operation) ([]driver.Statement, error) {
	if d.compileBlock != nil {
		<-d.compileBlock
	}

	return []driver.Statement{{SQL: "-- " + op.Kind().String()}}, nil
}

// Open returns a controllable session, which the driver remembers for a test to inspect.
func (d *fakeDriver) Open(context.Context, string) (driver.Conn, error) {
	c := &fakeConn{d: d, caps: fakeCaps()}

	d.mu.Lock()
	d.conn = c
	d.mu.Unlock()

	return c, nil
}

// Capture opens no change stream, which the fake has nothing behind.
func (*fakeDriver) Capture(context.Context, string, capture.Request) (capture.Stream, error) {
	return nil, capture.ErrUnsupported
}

// session returns the session the driver last opened.
func (d *fakeDriver) session() *fakeConn {
	d.mu.Lock()
	defer d.mu.Unlock()

	return d.conn
}

// fakeCaps builds a capability set that performs every operation lock-free.
func fakeCaps() capability.Set {
	rules := make(map[ir.Kind]capability.Rule, len(ir.Kinds()))
	for _, kind := range ir.Kinds() {
		rules[kind] = capability.Fixed(capability.Native(capability.LockFree))
	}

	set, _ := capability.NewSet(capability.Facts{Driver: "fake", Server: "1.0"}, rules)

	return set
}

// fakeConn is the fake driver's session, recording what a transaction did and whether a cutover ran.
type fakeConn struct {
	// d is the driver that opened the session.
	d *fakeDriver
	// caps are the session's capabilities.
	caps capability.Set

	// mu guards the transaction bookkeeping.
	mu sync.Mutex
	// inTx reports whether the session is inside a transaction right now.
	inTx bool
	// execInTx counts the statements run while inside a transaction.
	execInTx int
	// committed reports a transaction that committed.
	committed bool
	// rolledBack reports a transaction that rolled back.
	rolledBack bool
}

// Exec runs the driver's exec hook where it has one, and otherwise counts a statement inside a transaction.
func (c *fakeConn) Exec(ctx context.Context, _ driver.Statement) error {
	if c.d.onExec != nil {
		return c.d.onExec(ctx)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.inTx {
		c.execInTx++
	}

	return nil
}

// Query returns one row, or a value over the protocol budget where a test asks for "big".
func (*fakeConn) Query(_ context.Context, q driver.Query) (driver.Rows, error) {
	if q.SQL == "big" {
		big := strings.Repeat("x", wire.MaxResult+1024)

		return driver.Rows{Columns: []string{"n"}, Values: [][]*string{{&big}}}, nil
	}

	one := "1"

	return driver.Rows{Columns: []string{"n"}, Values: [][]*string{{&one}}}, nil
}

// Perform changes no rows.
func (*fakeConn) Perform(context.Context, driver.Query) (int64, error) { return 0, nil }

// Introspect returns an empty snapshot.
func (*fakeConn) Introspect(context.Context) (*schema.Snapshot, error) {
	return &schema.Snapshot{}, nil
}

// Lock takes a lock that releases to a no-op.
func (*fakeConn) Lock(context.Context) (driver.Unlock, error) {
	return func(context.Context) error { return nil }, nil
}

// Transact runs work, committing where it returns nil and rolling back otherwise, recording which.
func (c *fakeConn) Transact(ctx context.Context, work driver.Work) error {
	c.setInTx(true)
	err := work(ctx)
	c.setInTx(false)

	if err != nil {
		c.mark(&c.rolledBack)

		return err
	}

	c.mark(&c.committed)

	return nil
}

// Cutover runs the catch-up callback, which is what proves the server serves it while the cutover is open.
func (*fakeConn) Cutover(ctx context.Context, _ driver.Shadow, catchUp driver.CatchUp) error {
	return catchUp(ctx)
}

// Shadows admits every operation, so a test may reach Cutover.
func (*fakeConn) Shadows(ir.Operation) error { return nil }

// Admits admits every table.
func (*fakeConn) Admits(context.Context, driver.Shadow) error { return nil }

// CreateShadow returns no statements.
func (*fakeConn) CreateShadow(context.Context, driver.Shadow) ([]driver.Statement, error) {
	return nil, nil
}

// CopyChunk copies nothing and reports it done.
func (*fakeConn) CopyChunk(context.Context, driver.Shadow, []string, int) (driver.Sliced, error) {
	return driver.Sliced{Done: true}, nil
}

// ApplyChanges writes nothing.
func (*fakeConn) ApplyChanges(context.Context, driver.Shadow, []capture.Change) error { return nil }

// DropShadow returns no statements.
func (*fakeConn) DropShadow(driver.Shadow) ([]driver.Statement, error) { return nil, nil }

// DropRetired returns no statements.
func (*fakeConn) DropRetired(driver.Shadow) ([]driver.Statement, error) { return nil, nil }

// Capabilities reports the session's capabilities.
func (c *fakeConn) Capabilities() capability.Set { return c.caps }

// History returns an empty store.
func (c *fakeConn) History() history.Store { return fakeStore{} }

// Seeds returns an empty store.
func (c *fakeConn) Seeds() history.Store { return fakeStore{} }

// ServerVersion reports the fake server's version.
func (*fakeConn) ServerVersion() string { return "1.0" }

// Close releases nothing.
func (*fakeConn) Close(context.Context) error { return nil }

// setInTx records whether the session is inside a transaction.
func (c *fakeConn) setInTx(in bool) {
	c.mu.Lock()
	c.inTx = in
	c.mu.Unlock()
}

// mark sets one of the transaction-outcome flags under the lock.
func (c *fakeConn) mark(flag *bool) {
	c.mu.Lock()
	*flag = true
	c.mu.Unlock()
}

// outcome reports the transaction bookkeeping a test inspects.
func (c *fakeConn) outcome() (execInTx int, committed, rolledBack bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.execInTx, c.committed, c.rolledBack
}

// fakeStore is an empty history store, enough for Open to report its two stores.
type fakeStore struct{}

// Ensure does nothing.
func (fakeStore) Ensure(context.Context) error { return nil }

// Record records nothing.
func (fakeStore) Record(context.Context, history.Record) error { return nil }

// List returns no runs.
func (fakeStore) List(context.Context) ([]history.Record, error) { return nil, nil }

// Latest returns no run.
func (fakeStore) Latest(context.Context) (history.Record, bool, error) {
	return history.Record{}, false, nil
}

// MarkFailed records nothing.
func (fakeStore) MarkFailed(context.Context, history.Record, error) error { return nil }

// MarkDirty records nothing.
func (fakeStore) MarkDirty(context.Context, history.Record, int32, error) error { return nil }

// MarkResolved records nothing.
func (fakeStore) MarkResolved(context.Context, history.Record, string) error { return nil }

// fakePlugin wires a proxy to a serve loop over pipes serving d, and returns a way to crash the plugin.
func fakePlugin(t *testing.T, d driver.Driver) (*proxy, func()) {
	t.Helper()

	pluginReads, hostWrites := io.Pipe()
	hostReads, pluginWrites := io.Pipe()

	serveCtx, cancelServe := context.WithCancel(context.Background())
	done := make(chan struct{})

	go func() {
		defer close(done)

		_ = serve.Serve(serveCtx, pluginReads, pluginWrites, func(driver.Options) (driver.Driver, error) { return d, nil })
	}()

	p := newProxy(driver.Options{}, "in-process-fake")
	p.dial = func(context.Context) (*transport, error) {
		stop := func() error {
			cancelServe()
			_ = hostWrites.Close()
			_ = pluginWrites.Close()
			_ = hostReads.Close()
			_ = pluginReads.Close()
			<-done

			return nil
		}

		return &transport{reader: hostReads, writer: hostWrites, stop: stop}, nil
	}

	crash := func() {
		_ = pluginWrites.CloseWithError(errors.New("the plugin crashed"))
		_ = pluginReads.CloseWithError(errors.New("the plugin crashed"))
		cancelServe()
	}

	t.Cleanup(func() { _ = p.Close(context.Background()) })

	return p, crash
}

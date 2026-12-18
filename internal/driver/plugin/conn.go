package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/tosunlab/migr/internal/capability"
	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/driver/wire"
	"github.com/tosunlab/migr/internal/history"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

// conn is one open session served by the plugin, addressed by an opaque handle on one peer.
type conn struct {
	// p is the proxy the session's calls go through.
	p *proxy
	// peer is the channel the session was opened on, so a handle is refused after a restart.
	peer *wire.Peer
	// handle is the session's opaque id on the plugin.
	handle string
	// serverVersion is the connected server's version, read once at Open.
	serverVersion string
	// catalog is the database the session is connected to, read once at Open.
	catalog string
	// caps are the session's capabilities, their facts from Open and each verdict resolved on demand.
	caps capability.Set
	// ifaces are the optional session-level interfaces the plugin reported.
	ifaces map[string]bool
	// historyStore and seedsStore are the session's two history stores.
	historyStore *store
	seedsStore   *store
	// closeOnce ensures the session is closed exactly once.
	closeOnce sync.Once
	// resolveMu guards the resolved-verdict cache.
	resolveMu sync.Mutex
	// resolved caches a verdict per operation, so a repeated resolve costs no second RPC.
	resolved map[string]capability.Verdict
}

// newConn builds a session proxy, its capabilities and its two stores, from an Open result on one peer.
func newConn(p *proxy, peer *wire.Peer, res wire.OpenResult) (*conn, error) {
	c := &conn{
		p:             p,
		peer:          peer,
		handle:        res.Conn,
		serverVersion: res.ServerVersion,
		catalog:       res.Catalog,
		ifaces:        toSet(res.Interfaces),
		resolved:      make(map[string]capability.Verdict),
	}

	caps, err := capability.NewSet(res.Capabilities, c.rules())
	if err != nil {
		return nil, fmt.Errorf("rebuilding the plugin's capabilities: %w", err)
	}

	c.caps = caps
	c.historyStore = &store{p: p, peer: peer, conn: res.Conn, name: wire.StoreHistory, ifaces: toSet(res.Stores.History)}
	c.seedsStore = &store{p: p, peer: peer, conn: res.Conn, name: wire.StoreSeeds, ifaces: toSet(res.Stores.Seeds)}

	return c, nil
}

// call makes one RPC on this session's own peer, refusing the handle after a plugin restart.
func (c *conn) call(ctx context.Context, method string, params, result any) error {
	return c.p.callOn(ctx, c.peer, method, params, result)
}

// rules maps every operation kind to the one rule that resolves a verdict over the wire.
func (c *conn) rules() map[ir.Kind]capability.Rule {
	rules := make(map[ir.Kind]capability.Rule, len(ir.Kinds()))
	for _, kind := range ir.Kinds() {
		rules[kind] = c.resolve
	}

	return rules
}

// resolve answers a capability verdict for one operation, from the cache or the plugin, noting a transport failure.
func (c *conn) resolve(op ir.Operation) capability.Verdict {
	encoded, err := wire.EncodeOp(op)
	if err != nil {
		return capability.Unsupported("the plugin proxy could not encode this operation: " + err.Error())
	}

	key := string(encoded)

	if v, ok := c.cached(key); ok {
		return v
	}

	var res wire.VerdictResult
	if err := c.call(c.p.base(), wire.MethodResolve, wire.ResolveParams{Conn: c.handle, Op: encoded}, &res); err != nil {
		c.p.note(err)

		return capability.Unsupported("the plugin could not resolve this operation: " + err.Error())
	}

	return c.store(key, res.Verdict.Value())
}

// cached returns a resolved verdict, and whether one was held.
func (c *conn) cached(key string) (capability.Verdict, bool) {
	c.resolveMu.Lock()
	defer c.resolveMu.Unlock()

	v, ok := c.resolved[key]

	return v, ok
}

// store records a resolved verdict against its operation and returns it.
func (c *conn) store(key string, v capability.Verdict) capability.Verdict {
	c.resolveMu.Lock()
	c.resolved[key] = v
	c.resolveMu.Unlock()

	return v
}

// Exec runs one compiled statement, inside this session's transaction when it has one open.
func (c *conn) Exec(ctx context.Context, stmt driver.Statement) error {
	return c.call(ctx, wire.MethodExec, wire.ExecParams{Conn: c.handle, Tx: txOf(ctx), Statement: stmt}, nil)
}

// Query runs one read a migration wrote and returns its text.
func (c *conn) Query(ctx context.Context, q driver.Query) (driver.Rows, error) {
	var res wire.RowsResult
	if err := c.call(ctx, wire.MethodQuery, wire.QueryParams{Conn: c.handle, Tx: txOf(ctx), Query: wire.QueryOf(q)}, &res); err != nil {
		return driver.Rows{}, err
	}

	return res.Rows.Value(), nil
}

// Perform runs one statement a migration sent and reports how many rows it changed.
func (c *conn) Perform(ctx context.Context, q driver.Query) (int64, error) {
	var res wire.PerformResult
	if err := c.call(ctx, wire.MethodPerform, wire.QueryParams{Conn: c.handle, Tx: txOf(ctx), Query: wire.QueryOf(q)}, &res); err != nil {
		return 0, err
	}

	return res.RowsAffected, nil
}

// Introspect reads this session's namespace as a snapshot.
func (c *conn) Introspect(ctx context.Context) (*schema.Snapshot, error) {
	var res wire.SnapshotResult
	if err := c.call(ctx, wire.MethodIntrospect, wire.ConnRef{Conn: c.handle, Tx: txOf(ctx)}, &res); err != nil {
		return nil, err
	}

	return wire.DecodeSnapshot(res.Snapshot)
}

// Lock takes the migration lock and returns the release that must always run.
func (c *conn) Lock(ctx context.Context) (driver.Unlock, error) {
	var res wire.LockResult

	err := c.lockCreate(ctx, &res)
	if err != nil {
		return nil, err
	}

	handle := res.Lock

	return func(uctx context.Context) error {
		return c.call(uctx, wire.MethodUnlock, wire.UnlockParams{Lock: handle}, nil)
	}, nil
}

// lockCreate takes the lock, releasing it if the call is canceled after the plugin had already held it.
func (c *conn) lockCreate(ctx context.Context, res *wire.LockResult) error {
	return c.p.callCreate(ctx, wire.MethodLock, wire.LockParams{Conn: c.handle}, res,
		func(outliving context.Context, body json.RawMessage) {
			var orphan wire.UnlockParams
			if json.Unmarshal(body, &orphan) == nil && orphan.Lock != "" {
				_ = c.call(outliving, wire.MethodUnlock, orphan, nil)
			}
		})
}

// Transact runs work inside one transaction, committing it only if work returns nil.
func (c *conn) Transact(ctx context.Context, work driver.Work) error {
	var begun wire.BeginResult

	err := c.p.callCreate(ctx, wire.MethodBegin, wire.LockParams{Conn: c.handle}, &begun,
		func(outliving context.Context, body json.RawMessage) {
			var orphan wire.BeginResult
			if json.Unmarshal(body, &orphan) == nil && orphan.Tx != "" {
				_ = c.call(outliving, wire.MethodEnd, wire.EndParams{Tx: orphan.Tx, Commit: false}, nil)
			}
		})
	if err != nil {
		return err
	}

	workErr := work(withTx(ctx, begun.Tx))

	endErr := c.call(context.WithoutCancel(ctx), wire.MethodEnd,
		wire.EndParams{Tx: begun.Tx, Commit: workErr == nil}, nil)

	if workErr != nil {
		return errorsJoin(workErr, endErr)
	}

	return endErr
}

// Capabilities reports what this server can do, resolved against the version detected at Open.
func (c *conn) Capabilities() capability.Set {
	return c.caps
}

// History returns this session's view of the migration history.
func (c *conn) History() history.Store {
	return c.historyStore
}

// Seeds returns this session's view of the seed history.
func (c *conn) Seeds() history.Store {
	return c.seedsStore
}

// ServerVersion returns the connected server's version, as the driver detected it at Open.
func (c *conn) ServerVersion() string {
	return c.serverVersion
}

// Catalog returns the database this session is connected to, where the plugin names one.
func (c *conn) Catalog() string {
	return c.catalog
}

// Close ends the session on the plugin, which keeps the plugin running for the proxy's life.
func (c *conn) Close(ctx context.Context) error {
	var err error

	c.closeOnce.Do(func() {
		err = c.call(ctx, wire.MethodCloseConn, wire.LockParams{Conn: c.handle}, nil)
	})

	return err
}

// Declares reports whether the plugin's session implements the named optional session interface.
func (c *conn) Declares(name string) bool {
	return c.ifaces[name]
}

// errorsJoin joins a work error with an end error, dropping a nil end error.
func errorsJoin(work, end error) error {
	if end == nil {
		return work
	}

	return fmt.Errorf("%w (and ending its transaction: %w)", work, end)
}

// compile-time proof that the session proxy is a Conn and every optional session interface.
var (
	_ driver.Conn               = (*conn)(nil)
	_ driver.Expander           = (*conn)(nil)
	_ driver.Assessor           = (*conn)(nil)
	_ driver.Rewriter           = (*conn)(nil)
	_ driver.Chunker            = (*conn)(nil)
	_ driver.Repairer           = (*conn)(nil)
	_ driver.InvalidIndexReader = (*conn)(nil)
	_ driver.Sizer              = (*conn)(nil)
	_ driver.LagReader          = (*conn)(nil)
	_ driver.CaptureKeeper      = (*conn)(nil)
	_ driver.Cataloged          = (*conn)(nil)
	_ driver.Shadower           = (*conn)(nil)
	_ driver.Declarer           = (*conn)(nil)
)

package serve

import (
	"context"
	"encoding/json"

	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/driver/wire"
	"github.com/tosunlab/migr/internal/ir"
)

// connRoutes are the session methods, every optional one included.
func (s *server) connRoutes() map[string]routeFunc {
	return map[string]routeFunc{
		wire.MethodExec:             s.exec,
		wire.MethodQuery:            s.query,
		wire.MethodPerform:          s.perform,
		wire.MethodIntrospect:       s.introspect,
		wire.MethodLock:             s.lock,
		wire.MethodUnlock:           s.unlock,
		wire.MethodBegin:            s.begin,
		wire.MethodEnd:              s.end,
		wire.MethodCloseConn:        s.closeConn,
		wire.MethodResolve:          s.resolve,
		wire.MethodExpand:           s.expand,
		wire.MethodAssess:           s.assess,
		wire.MethodRewrite:          s.rewrite,
		wire.MethodChunk:            s.chunk,
		wire.MethodRepair:           s.repair,
		wire.MethodInvalidIndexes:   s.invalidIndexes,
		wire.MethodTableSize:        s.tableSize,
		wire.MethodReplicaLag:       s.replicaLag,
		wire.MethodCaptureResources: s.captureResources,
		wire.MethodReleaseCapture:   s.releaseCapture,
	}
}

// exec runs one compiled statement on a session.
func (s *server) exec(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.ExecParams](params)
	if err != nil {
		return nil, err
	}

	entry, err := s.conn(p.Conn)
	if err != nil {
		return nil, err
	}

	return struct{}{}, entry.conn.Exec(ctx, p.Statement)
}

// query runs one read a migration wrote and returns its text.
func (s *server) query(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.QueryParams](params)
	if err != nil {
		return nil, err
	}

	entry, err := s.conn(p.Conn)
	if err != nil {
		return nil, err
	}

	rows, err := entry.conn.Query(ctx, p.Query.Value())
	if err != nil {
		return nil, err
	}

	return wire.RowsResult{Rows: wire.RowsOf(rows)}, nil
}

// perform runs one statement a migration sent and reports how many rows it changed.
func (s *server) perform(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.QueryParams](params)
	if err != nil {
		return nil, err
	}

	entry, err := s.conn(p.Conn)
	if err != nil {
		return nil, err
	}

	affected, err := entry.conn.Perform(ctx, p.Query.Value())
	if err != nil {
		return nil, err
	}

	return wire.PerformResult{RowsAffected: affected}, nil
}

// introspect reads a session's namespace as a snapshot.
func (s *server) introspect(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.ConnRef](params)
	if err != nil {
		return nil, err
	}

	entry, err := s.conn(p.Conn)
	if err != nil {
		return nil, err
	}

	snap, err := entry.conn.Introspect(ctx)
	if err != nil {
		return nil, err
	}

	encoded, err := wire.EncodeSnapshot(snap)
	if err != nil {
		return nil, err
	}

	return wire.SnapshotResult{Snapshot: encoded}, nil
}

// lock takes the migration lock on a session, returning a handle its release acts on.
func (s *server) lock(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.LockParams](params)
	if err != nil {
		return nil, err
	}

	entry, err := s.conn(p.Conn)
	if err != nil {
		return nil, err
	}

	unlock, err := entry.conn.Lock(ctx)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	handle := s.handleFor("l")
	s.locks[handle] = unlock
	s.mu.Unlock()

	return wire.LockResult{Lock: handle}, nil
}

// unlock releases one held migration lock, and is nothing where it is already released.
func (s *server) unlock(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.UnlockParams](params)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	unlock := s.locks[p.Lock]
	delete(s.locks, p.Lock)
	s.mu.Unlock()

	if unlock == nil {
		return struct{}{}, nil
	}

	return struct{}{}, unlock(ctx)
}

// resolve answers a capability verdict for one operation on a session.
func (s *server) resolve(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.ResolveParams](params)
	if err != nil {
		return nil, err
	}

	entry, err := s.conn(p.Conn)
	if err != nil {
		return nil, err
	}

	op, err := wire.DecodeOp(p.Op)
	if err != nil {
		return nil, err
	}

	return wire.VerdictResult{Verdict: wire.VerdictOf(entry.conn.Capabilities().Resolve(op))}, nil
}

// closeConn ends a session's I/O but keeps its entry, so its pure answers (verdicts, rewrites) survive its close.
func (s *server) closeConn(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.LockParams](params)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	entry := s.conns[p.Conn]
	alreadyClosed := entry != nil && entry.closed
	if entry != nil {
		entry.closed = true
	}
	s.mu.Unlock()

	if entry == nil || alreadyClosed {
		return struct{}{}, nil
	}

	entry.cancel()

	return struct{}{}, entry.conn.Close(ctx)
}

// expand produces the statements one operation becomes on a session that emulates it.
func (s *server) expand(ctx context.Context, params json.RawMessage) (any, error) {
	entry, op, err := s.opOn(params)
	if err != nil {
		return nil, err
	}

	expander, ok := entry.conn.(driver.Expander)
	if !ok {
		return nil, notImplemented("Expander")
	}

	stmts, err := expander.Expand(ctx, op)
	if err != nil {
		return nil, err
	}

	return wire.StatementsResult{Statements: stmts}, nil
}

// assess confirms a verdict at its cheaper cost where the table meets its condition, else leaves it.
func (s *server) assess(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.AssessParams](params)
	if err != nil {
		return nil, err
	}

	entry, err := s.conn(p.Conn)
	if err != nil {
		return nil, err
	}

	assessor, ok := entry.conn.(driver.Assessor)
	if !ok {
		return nil, notImplemented("Assessor")
	}

	op, err := wire.DecodeOp(p.Op)
	if err != nil {
		return nil, err
	}

	verdict, err := assessor.Assess(ctx, op, p.Verdict.Value())
	if err != nil {
		return nil, err
	}

	return wire.VerdictResult{Verdict: wire.VerdictOf(verdict)}, nil
}

// rewrite returns a safer way to perform an operation, and whether the server has one.
func (s *server) rewrite(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.RewriteParams](params)
	if err != nil {
		return nil, err
	}

	entry, err := s.conn(p.Conn)
	if err != nil {
		return nil, err
	}

	rewriter, ok := entry.conn.(driver.Rewriter)
	if !ok {
		return nil, notImplemented("Rewriter")
	}

	op, err := wire.DecodeOp(p.Op)
	if err != nil {
		return nil, err
	}

	rewrite, has := rewriter.Rewrite(op)

	return wire.RewriteResult{Rewrite: rewrite, OK: has}, nil
}

// chunk runs one chunk of a data operation inside the session's open transaction.
func (s *server) chunk(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.ChunkParams](params)
	if err != nil {
		return nil, err
	}

	entry, err := s.conn(p.Conn)
	if err != nil {
		return nil, err
	}

	chunker, ok := entry.conn.(driver.Chunker)
	if !ok {
		return nil, notImplemented("Chunker")
	}

	slice, err := p.Slice.Value()
	if err != nil {
		return nil, err
	}

	sliced, err := chunker.Chunk(ctx, slice)
	if err != nil {
		return nil, err
	}

	return wire.SlicedResult{Sliced: wire.SlicedOf(sliced)}, nil
}

// repair cleans up what a statement outside any transaction left behind.
func (s *server) repair(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.RepairParams](params)
	if err != nil {
		return nil, err
	}

	entry, err := s.conn(p.Conn)
	if err != nil {
		return nil, err
	}

	repairer, ok := entry.conn.(driver.Repairer)
	if !ok {
		return nil, notImplemented("Repairer")
	}

	op, err := wire.DecodeOp(p.Op)
	if err != nil {
		return nil, err
	}

	repaired, err := repairer.Repair(ctx, op, p.Statement, driver.RepairTime(p.When), wire.ErrDataToError(p.Cause))
	if err != nil {
		return nil, err
	}

	return wire.RepairedResult{Repaired: repaired}, nil
}

// invalidIndexes lists the unusable indexes a failed concurrent build left in a session's namespace.
func (s *server) invalidIndexes(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.ConnRef](params)
	if err != nil {
		return nil, err
	}

	entry, err := s.conn(p.Conn)
	if err != nil {
		return nil, err
	}

	reader, ok := entry.conn.(driver.InvalidIndexReader)
	if !ok {
		return nil, notImplemented("InvalidIndexReader")
	}

	indexes, err := reader.InvalidIndexes(ctx)
	if err != nil {
		return nil, err
	}

	return wire.InvalidIndexesResult{Indexes: indexes}, nil
}

// tableSize reports a table's bytes and whether it exists, on a session that can measure it.
func (s *server) tableSize(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.TableSizeParams](params)
	if err != nil {
		return nil, err
	}

	entry, err := s.conn(p.Conn)
	if err != nil {
		return nil, err
	}

	sizer, ok := entry.conn.(driver.Sizer)
	if !ok {
		return nil, notImplemented("Sizer")
	}

	size, exists, err := sizer.TableSize(ctx, p.Table)
	if err != nil {
		return nil, err
	}

	return wire.TableSizeResult{Size: size, OK: exists}, nil
}

// replicaLag reports how far each replica of a session's server trails.
func (s *server) replicaLag(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.ConnRef](params)
	if err != nil {
		return nil, err
	}

	entry, err := s.conn(p.Conn)
	if err != nil {
		return nil, err
	}

	reader, ok := entry.conn.(driver.LagReader)
	if !ok {
		return nil, notImplemented("LagReader")
	}

	lags, err := reader.ReplicaLag(ctx)
	if err != nil {
		return nil, err
	}

	return wire.LagsResult{Lags: wire.LagsOf(lags)}, nil
}

// captureResources lists the change-stream resources a session's server holds for migr.
func (s *server) captureResources(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.ConnRef](params)
	if err != nil {
		return nil, err
	}

	entry, err := s.conn(p.Conn)
	if err != nil {
		return nil, err
	}

	keeper, ok := entry.conn.(driver.CaptureKeeper)
	if !ok {
		return nil, notImplemented("CaptureKeeper")
	}

	resources, err := keeper.CaptureResources(ctx)
	if err != nil {
		return nil, err
	}

	return wire.CaptureResourcesResult{Resources: resources}, nil
}

// releaseCapture drops one change-stream resource by name.
func (s *server) releaseCapture(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.ReleaseCaptureParams](params)
	if err != nil {
		return nil, err
	}

	entry, err := s.conn(p.Conn)
	if err != nil {
		return nil, err
	}

	keeper, ok := entry.conn.(driver.CaptureKeeper)
	if !ok {
		return nil, notImplemented("CaptureKeeper")
	}

	return struct{}{}, keeper.ReleaseCapture(ctx, p.Name)
}

// opOn resolves the session and decodes the operation an optional method acts on.
func (s *server) opOn(params json.RawMessage) (*connEntry, ir.Operation, error) {
	p, err := decode[wire.OpParams](params)
	if err != nil {
		return nil, nil, err
	}

	entry, err := s.conn(p.Conn)
	if err != nil {
		return nil, nil, err
	}

	op, err := wire.DecodeOp(p.Op)
	if err != nil {
		return nil, nil, err
	}

	return entry, op, nil
}

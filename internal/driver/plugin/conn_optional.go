package plugin

import (
	"context"

	"github.com/tosunlab/migr/internal/capability"
	"github.com/tosunlab/migr/internal/capture"
	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/driver/wire"
	"github.com/tosunlab/migr/internal/ir"
)

// Expand produces the statements one operation becomes on this session.
func (c *conn) Expand(ctx context.Context, op ir.Operation) ([]driver.Statement, error) {
	encoded, err := wire.EncodeOp(op)
	if err != nil {
		return nil, err
	}

	var res wire.StatementsResult
	if err := c.call(ctx, wire.MethodExpand, wire.OpParams{Conn: c.handle, Tx: txOf(ctx), Op: encoded}, &res); err != nil {
		return nil, err
	}

	return res.Statements, nil
}

// Assess confirms a verdict at its cheaper cost where the table meets its condition, else unchanged.
func (c *conn) Assess(ctx context.Context, op ir.Operation, v capability.Verdict) (capability.Verdict, error) {
	encoded, err := wire.EncodeOp(op)
	if err != nil {
		return v, err
	}

	params := wire.AssessParams{Conn: c.handle, Tx: txOf(ctx), Op: encoded, Verdict: wire.VerdictOf(v)}

	var res wire.VerdictResult
	if err := c.call(ctx, wire.MethodAssess, params, &res); err != nil {
		return v, err
	}

	return res.Verdict.Value(), nil
}

// Rewrite returns a safer way to perform an operation, false where there is none, noting a transport failure.
func (c *conn) Rewrite(op ir.Operation) (driver.Rewrite, bool) {
	encoded, err := wire.EncodeOp(op)
	if err != nil {
		c.p.note(err)

		return driver.Rewrite{}, false
	}

	var res wire.RewriteResult
	if err := c.call(c.p.base(), wire.MethodRewrite, wire.RewriteParams{Conn: c.handle, Op: encoded}, &res); err != nil {
		c.p.note(err)

		return driver.Rewrite{}, false
	}

	return res.Rewrite, res.OK
}

// Chunk runs one slice inside the session's open transaction, and reports where it ended.
func (c *conn) Chunk(ctx context.Context, s driver.Slice) (driver.Sliced, error) {
	slice, err := wire.SliceOf(s)
	if err != nil {
		return driver.Sliced{}, err
	}

	var res wire.SlicedResult
	if err := c.call(ctx, wire.MethodChunk, wire.ChunkParams{Conn: c.handle, Tx: txOf(ctx), Slice: slice}, &res); err != nil {
		return driver.Sliced{}, err
	}

	return res.Sliced.Value(), nil
}

// Repair inspects and cleans up what a statement outside any transaction left behind.
func (c *conn) Repair(ctx context.Context, op ir.Operation, stmt driver.Statement, when driver.RepairTime, cause error) (driver.Repaired, error) {
	encoded, err := wire.EncodeOp(op)
	if err != nil {
		return driver.Repaired{}, err
	}

	params := wire.RepairParams{Conn: c.handle, Tx: txOf(ctx), Op: encoded, Statement: stmt,
		When: string(when), Cause: wire.EncodeError(cause)}

	var res wire.RepairedResult
	if err := c.call(ctx, wire.MethodRepair, params, &res); err != nil {
		return driver.Repaired{}, err
	}

	return res.Repaired, nil
}

// InvalidIndexes lists every unusable index in this session's namespace.
func (c *conn) InvalidIndexes(ctx context.Context) ([]driver.InvalidIndex, error) {
	var res wire.InvalidIndexesResult
	if err := c.call(ctx, wire.MethodInvalidIndexes, wire.ConnRef{Conn: c.handle, Tx: txOf(ctx)}, &res); err != nil {
		return nil, err
	}

	return res.Indexes, nil
}

// TableSize returns a table's bytes and whether it exists.
func (c *conn) TableSize(ctx context.Context, table string) (int64, bool, error) {
	var res wire.TableSizeResult
	if err := c.call(ctx, wire.MethodTableSize, wire.TableSizeParams{Conn: c.handle, Tx: txOf(ctx), Table: table}, &res); err != nil {
		return 0, false, err
	}

	return res.Size, res.OK, nil
}

// ReplicaLag reports every replica this session knows of.
func (c *conn) ReplicaLag(ctx context.Context) ([]driver.Lag, error) {
	var res wire.LagsResult
	if err := c.call(ctx, wire.MethodReplicaLag, wire.ConnRef{Conn: c.handle, Tx: txOf(ctx)}, &res); err != nil {
		return nil, err
	}

	return wire.Values(res.Lags), nil
}

// CaptureResources returns every change-stream resource migr's derived names cover on this database.
func (c *conn) CaptureResources(ctx context.Context) ([]driver.CaptureResource, error) {
	var res wire.CaptureResourcesResult
	if err := c.call(ctx, wire.MethodCaptureResources, wire.ConnRef{Conn: c.handle, Tx: txOf(ctx)}, &res); err != nil {
		return nil, err
	}

	return res.Resources, nil
}

// ReleaseCapture drops one change-stream resource by name.
func (c *conn) ReleaseCapture(ctx context.Context, name string) error {
	return c.call(ctx, wire.MethodReleaseCapture, wire.ReleaseCaptureParams{Conn: c.handle, Tx: txOf(ctx), Name: name}, nil)
}

// Shadows reports why an operation cannot be shadowed, nil where it can, noting and refusing on a transport failure.
func (c *conn) Shadows(op ir.Operation) error {
	encoded, err := wire.EncodeOp(op)
	if err != nil {
		return err
	}

	if err := c.call(c.p.base(), wire.MethodShadows, wire.OpParams{Conn: c.handle, Op: encoded}, nil); err != nil {
		c.p.note(err)

		return err
	}

	return nil
}

// Admits reports why this table cannot be changed through a shadow here, and nil where it can.
func (c *conn) Admits(ctx context.Context, s driver.Shadow) error {
	shadow, err := wire.ShadowOf(s)
	if err != nil {
		return err
	}

	return c.call(ctx, wire.MethodAdmits, wire.ShadowParams{Conn: c.handle, Tx: txOf(ctx), Shadow: shadow}, nil)
}

// CreateShadow returns the statements creating the shadow, already carrying the operations.
func (c *conn) CreateShadow(ctx context.Context, s driver.Shadow) ([]driver.Statement, error) {
	return c.shadowStatements(ctx, wire.MethodCreateShadow, s)
}

// CopyChunk copies the rows after a key into the shadow inside the open transaction.
func (c *conn) CopyChunk(ctx context.Context, s driver.Shadow, after []string, rows int) (driver.Sliced, error) {
	shadow, err := wire.ShadowOf(s)
	if err != nil {
		return driver.Sliced{}, err
	}

	params := wire.CopyChunkParams{Conn: c.handle, Tx: txOf(ctx), Shadow: shadow, After: wire.Strs(after), Rows: rows}

	var res wire.SlicedResult
	if err := c.call(ctx, wire.MethodCopyChunk, params, &res); err != nil {
		return driver.Sliced{}, err
	}

	return res.Sliced.Value(), nil
}

// ApplyChanges writes captured changes to the shadow inside the open transaction.
func (c *conn) ApplyChanges(ctx context.Context, s driver.Shadow, changes []capture.Change) error {
	shadow, err := wire.ShadowOf(s)
	if err != nil {
		return err
	}

	params := wire.ApplyChangesParams{Conn: c.handle, Tx: txOf(ctx), Shadow: shadow, Changes: wire.ChangesOf(changes)}

	return c.call(ctx, wire.MethodApplyChanges, params, nil)
}

// Cutover takes the brief lock, catches the shadow up through the host's callback, and swaps it in.
func (c *conn) Cutover(ctx context.Context, s driver.Shadow, catchUp driver.CatchUp) error {
	shadow, err := wire.ShadowOf(s)
	if err != nil {
		return err
	}

	id := c.p.registerCatchUp(catchUp)
	defer c.p.unregisterCatchUp(id)

	params := wire.CutoverParams{Conn: c.handle, Tx: txOf(ctx), Shadow: shadow, CatchUp: id}

	return c.call(ctx, wire.MethodCutover, params, nil)
}

// DropShadow returns the statements dropping the shadow, which are nothing where it does not exist.
func (c *conn) DropShadow(s driver.Shadow) ([]driver.Statement, error) {
	return c.shadowStatements(c.p.base(), wire.MethodDropShadow, s)
}

// DropRetired returns the statements dropping the retired original, which are nothing where it is gone.
func (c *conn) DropRetired(s driver.Shadow) ([]driver.Statement, error) {
	return c.shadowStatements(c.p.base(), wire.MethodDropRetired, s)
}

// shadowStatements asks the plugin for a shadow-table method's statements, encoding the shadow once.
func (c *conn) shadowStatements(ctx context.Context, method string, s driver.Shadow) ([]driver.Statement, error) {
	shadow, err := wire.ShadowOf(s)
	if err != nil {
		return nil, err
	}

	var res wire.StatementsResult
	if err := c.call(ctx, method, wire.ShadowParams{Conn: c.handle, Tx: txOf(ctx), Shadow: shadow}, &res); err != nil {
		return nil, err
	}

	return res.Statements, nil
}

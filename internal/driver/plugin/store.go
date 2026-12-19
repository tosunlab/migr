package plugin

import (
	"context"

	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/driver/wire"
	"github.com/tosunlab/migr/internal/history"
	"github.com/tosunlab/migr/internal/ir"
)

// store is one of a session's two history stores, addressed by the session handle and the store name.
type store struct {
	// p is the proxy the store's calls go through.
	p *proxy
	// peer is the channel the store's session was opened on, so a handle is refused after a restart.
	peer *wire.Peer
	// conn is the session handle the store belongs to.
	conn string
	// name is "history" or "seeds", naming which of the two stores this is.
	name string
	// ifaces are the optional store-level interfaces the plugin reported for this store.
	ifaces map[string]bool
}

// call makes one RPC on the store's own session peer, refusing the handle after a plugin restart.
func (s *store) call(ctx context.Context, method string, params, result any) error {
	return s.p.callOn(ctx, s.peer, method, params, result)
}

// ref names this store and the transaction a call runs under, where it has one.
func (s *store) ref(ctx context.Context) wire.StoreRef {
	return wire.StoreRef{Conn: s.conn, Store: s.name, Tx: txOf(ctx)}
}

// List returns every recorded run, in the order the runs happened.
func (s *store) List(ctx context.Context) ([]history.Record, error) {
	var res wire.RecordsResult
	if err := s.call(ctx, wire.MethodList, s.ref(ctx), &res); err != nil {
		return nil, err
	}

	return records(res.Records)
}

// Ensure creates the history table if this database does not have it yet.
func (s *store) Ensure(ctx context.Context) error {
	return s.call(ctx, wire.MethodEnsure, s.ref(ctx), nil)
}

// Record appends a run that completed.
func (s *store) Record(ctx context.Context, rec history.Record) error {
	return s.call(ctx, wire.MethodRecord, wire.RecordParams{Conn: s.conn, Store: s.name, Tx: txOf(ctx), Record: wire.RecordOf(rec)}, nil)
}

// Latest returns the most recent run, and whether there has been one at all.
func (s *store) Latest(ctx context.Context) (history.Record, bool, error) {
	var res wire.LatestResult
	if err := s.call(ctx, wire.MethodLatest, s.ref(ctx), &res); err != nil {
		return history.Record{}, false, err
	}

	rec, err := res.Record.Value()
	if err != nil {
		return history.Record{}, false, err
	}

	return rec, res.Exists, nil
}

// MarkFailed appends a run that failed without changing the schema.
func (s *store) MarkFailed(ctx context.Context, rec history.Record, cause error) error {
	params := wire.MarkFailedParams{Conn: s.conn, Store: s.name, Tx: txOf(ctx),
		Record: wire.RecordOf(rec), Cause: wire.EncodeError(cause)}

	return s.call(ctx, wire.MethodMarkFailed, params, nil)
}

// MarkDirty appends a run that failed partway, naming the last statement that succeeded.
func (s *store) MarkDirty(ctx context.Context, rec history.Record, lastStatement int32, cause error) error {
	params := wire.MarkDirtyParams{Conn: s.conn, Store: s.name, Tx: txOf(ctx),
		Record: wire.RecordOf(rec), LastStatement: lastStatement, Cause: wire.EncodeError(cause)}

	return s.call(ctx, wire.MethodMarkDirty, params, nil)
}

// MarkResolved appends an operator's assertion that a migration left between states is settled.
func (s *store) MarkResolved(ctx context.Context, rec history.Record, reason string) error {
	params := wire.MarkResolvedParams{Conn: s.conn, Store: s.name, Tx: txOf(ctx),
		Record: wire.RecordOf(rec), Reason: reason}

	return s.call(ctx, wire.MethodMarkResolved, params, nil)
}

// SaveCheckpoint replaces the checkpoint of one migration and direction, inside the open transaction.
func (s *store) SaveCheckpoint(ctx context.Context, cp history.Checkpoint) error {
	params := wire.SaveCheckpointParams{Conn: s.conn, Store: s.name, Tx: txOf(ctx), Checkpoint: cp}

	return s.call(ctx, wire.MethodSaveCheckpoint, params, nil)
}

// Checkpoints returns every checkpoint recorded.
func (s *store) Checkpoints(ctx context.Context) ([]history.Checkpoint, error) {
	var res wire.CheckpointsResult
	if err := s.call(ctx, wire.MethodCheckpoints, s.ref(ctx), &res); err != nil {
		return nil, err
	}

	return res.Checkpoints, nil
}

// ClearCheckpoint removes the checkpoint of one migration and direction, where there is one.
func (s *store) ClearCheckpoint(ctx context.Context, version string, dir ir.Direction) error {
	params := wire.ClearCheckpointParams{Conn: s.conn, Store: s.name, Tx: txOf(ctx),
		Version: version, Direction: string(dir)}

	return s.call(ctx, wire.MethodClearCheckpoint, params, nil)
}

// RecordRelease records the release of one batch, inside the open transaction.
func (s *store) RecordRelease(ctx context.Context, r history.Release) error {
	params := wire.RecordReleaseParams{Conn: s.conn, Store: s.name, Tx: txOf(ctx), Release: r}

	return s.call(ctx, wire.MethodRecordRelease, params, nil)
}

// Releases returns every release recorded.
func (s *store) Releases(ctx context.Context) ([]history.Release, error) {
	var res wire.ReleasesResult
	if err := s.call(ctx, wire.MethodReleases, s.ref(ctx), &res); err != nil {
		return nil, err
	}

	return res.Releases, nil
}

// BeginShadow records a new shadow-table migration, unconfirmed, inside the open transaction.
func (s *store) BeginShadow(ctx context.Context, state history.ShadowState) error {
	return s.call(ctx, wire.MethodBeginShadow, s.stateParams(ctx, state), nil)
}

// SaveShadow records how far one shadow-table migration got, inside the open transaction.
func (s *store) SaveShadow(ctx context.Context, state history.ShadowState) error {
	return s.call(ctx, wire.MethodSaveShadow, s.stateParams(ctx, state), nil)
}

// ConfirmShadow records that the cutover of one shadow-table migration is confirmed.
func (s *store) ConfirmShadow(ctx context.Context, version string) error {
	return s.call(ctx, wire.MethodConfirmShadow, s.versionParams(ctx, version), nil)
}

// ShadowStates returns every shadow-table migration recorded.
func (s *store) ShadowStates(ctx context.Context) ([]history.ShadowState, error) {
	var res wire.ShadowStatesResult
	if err := s.call(ctx, wire.MethodShadowStates, s.ref(ctx), &res); err != nil {
		return nil, err
	}

	return res.States, nil
}

// ClearShadow removes the record of one shadow-table migration, where there is one.
func (s *store) ClearShadow(ctx context.Context, version string) error {
	return s.call(ctx, wire.MethodClearShadow, s.versionParams(ctx, version), nil)
}

// Declares reports whether the plugin's store implements the named optional store interface.
func (s *store) Declares(name string) bool {
	return s.ifaces[name]
}

// stateParams names a shadow-table state to write and the store and transaction to write it in.
func (s *store) stateParams(ctx context.Context, state history.ShadowState) wire.ShadowStateParams {
	return wire.ShadowStateParams{Conn: s.conn, Store: s.name, Tx: txOf(ctx), State: state}
}

// versionParams names the migration a shadow-table method acts on, and the store it is in.
func (s *store) versionParams(ctx context.Context, version string) wire.VersionParams {
	return wire.VersionParams{Conn: s.conn, Store: s.name, Tx: txOf(ctx), Version: version}
}

// records rebuilds every history record from the wire.
func records(encoded []wire.Record) ([]history.Record, error) {
	out := make([]history.Record, len(encoded))

	for i, r := range encoded {
		rec, err := r.Value()
		if err != nil {
			return nil, err
		}

		out[i] = rec
	}

	return out, nil
}

// compile-time proof that the store proxy is a Store and every optional store interface.
var (
	_ history.Store        = (*store)(nil)
	_ history.Checkpointer = (*store)(nil)
	_ history.Releaser     = (*store)(nil)
	_ history.Shadows      = (*store)(nil)
	_ driver.Declarer      = (*store)(nil)
)

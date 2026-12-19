package serve

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/tosunlab/migr/internal/driver/wire"
	"github.com/tosunlab/migr/internal/history"
	"github.com/tosunlab/migr/internal/ir"
)

// storeRoutes are the history-store methods, every optional one included.
func (s *server) storeRoutes() map[string]routeFunc {
	return map[string]routeFunc{
		wire.MethodEnsure:          s.ensure,
		wire.MethodRecord:          s.record,
		wire.MethodList:            s.list,
		wire.MethodLatest:          s.latest,
		wire.MethodMarkFailed:      s.markFailed,
		wire.MethodMarkDirty:       s.markDirty,
		wire.MethodMarkResolved:    s.markResolved,
		wire.MethodSaveCheckpoint:  s.saveCheckpoint,
		wire.MethodCheckpoints:     s.checkpoints,
		wire.MethodClearCheckpoint: s.clearCheckpoint,
		wire.MethodRecordRelease:   s.recordRelease,
		wire.MethodReleases:        s.releases,
		wire.MethodBeginShadow:     s.beginShadow,
		wire.MethodSaveShadow:      s.saveShadow,
		wire.MethodConfirmShadow:   s.confirmShadow,
		wire.MethodShadowStates:    s.shadowStates,
		wire.MethodClearShadow:     s.clearShadow,
	}
}

// store resolves a connection and one of its two history stores by name.
func (s *server) store(connHandle, name string) (history.Store, error) {
	entry, err := s.conn(connHandle)
	if err != nil {
		return nil, err
	}

	switch name {
	case wire.StoreHistory:
		return entry.conn.History(), nil
	case wire.StoreSeeds:
		return entry.conn.Seeds(), nil
	default:
		return nil, fmt.Errorf("unknown store %q", name)
	}
}

// ensure creates the history table where this database does not have it yet.
func (s *server) ensure(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.StoreRef](params)
	if err != nil {
		return nil, err
	}

	store, err := s.store(p.Conn, p.Store)
	if err != nil {
		return nil, err
	}

	return struct{}{}, store.Ensure(ctx)
}

// record appends a run that completed.
func (s *server) record(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.RecordParams](params)
	if err != nil {
		return nil, err
	}

	store, err := s.store(p.Conn, p.Store)
	if err != nil {
		return nil, err
	}

	rec, err := p.Record.Value()
	if err != nil {
		return nil, err
	}

	return struct{}{}, store.Record(ctx, rec)
}

// list returns every recorded run, in the order the runs happened.
func (s *server) list(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.StoreRef](params)
	if err != nil {
		return nil, err
	}

	store, err := s.store(p.Conn, p.Store)
	if err != nil {
		return nil, err
	}

	records, err := store.List(ctx)
	if err != nil {
		return nil, err
	}

	return wire.RecordsResult{Records: recordsOf(records)}, nil
}

// latest returns the most recent run and whether there has been one.
func (s *server) latest(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.StoreRef](params)
	if err != nil {
		return nil, err
	}

	store, err := s.store(p.Conn, p.Store)
	if err != nil {
		return nil, err
	}

	rec, exists, err := store.Latest(ctx)
	if err != nil {
		return nil, err
	}

	return wire.LatestResult{Record: wire.RecordOf(rec), Exists: exists}, nil
}

// markFailed appends a run that failed without changing the schema.
func (s *server) markFailed(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.MarkFailedParams](params)
	if err != nil {
		return nil, err
	}

	store, err := s.store(p.Conn, p.Store)
	if err != nil {
		return nil, err
	}

	rec, err := p.Record.Value()
	if err != nil {
		return nil, err
	}

	return struct{}{}, store.MarkFailed(ctx, rec, wire.ErrDataToError(p.Cause))
}

// markDirty appends a run that failed partway, naming the last statement that succeeded.
func (s *server) markDirty(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.MarkDirtyParams](params)
	if err != nil {
		return nil, err
	}

	store, err := s.store(p.Conn, p.Store)
	if err != nil {
		return nil, err
	}

	rec, err := p.Record.Value()
	if err != nil {
		return nil, err
	}

	return struct{}{}, store.MarkDirty(ctx, rec, p.LastStatement, wire.ErrDataToError(p.Cause))
}

// markResolved appends an operator's assertion that a left-between-states migration is settled.
func (s *server) markResolved(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.MarkResolvedParams](params)
	if err != nil {
		return nil, err
	}

	store, err := s.store(p.Conn, p.Store)
	if err != nil {
		return nil, err
	}

	rec, err := p.Record.Value()
	if err != nil {
		return nil, err
	}

	return struct{}{}, store.MarkResolved(ctx, rec, p.Reason)
}

// saveCheckpoint replaces the checkpoint of one migration and direction inside the open transaction.
func (s *server) saveCheckpoint(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.SaveCheckpointParams](params)
	if err != nil {
		return nil, err
	}

	cp, err := s.checkpointer(p.Conn, p.Store)
	if err != nil {
		return nil, err
	}

	return struct{}{}, cp.SaveCheckpoint(ctx, p.Checkpoint)
}

// checkpoints returns every checkpoint recorded.
func (s *server) checkpoints(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.StoreRef](params)
	if err != nil {
		return nil, err
	}

	cp, err := s.checkpointer(p.Conn, p.Store)
	if err != nil {
		return nil, err
	}

	recorded, err := cp.Checkpoints(ctx)
	if err != nil {
		return nil, err
	}

	return wire.CheckpointsResult{Checkpoints: recorded}, nil
}

// clearCheckpoint removes the checkpoint of one migration and direction.
func (s *server) clearCheckpoint(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.ClearCheckpointParams](params)
	if err != nil {
		return nil, err
	}

	cp, err := s.checkpointer(p.Conn, p.Store)
	if err != nil {
		return nil, err
	}

	return struct{}{}, cp.ClearCheckpoint(ctx, p.Version, ir.Direction(p.Direction))
}

// recordRelease records the release one batch ran under, inside the open transaction.
func (s *server) recordRelease(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.RecordReleaseParams](params)
	if err != nil {
		return nil, err
	}

	rl, err := s.releaser(p.Conn, p.Store)
	if err != nil {
		return nil, err
	}

	return struct{}{}, rl.RecordRelease(ctx, p.Release)
}

// releases returns every release recorded.
func (s *server) releases(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.StoreRef](params)
	if err != nil {
		return nil, err
	}

	rl, err := s.releaser(p.Conn, p.Store)
	if err != nil {
		return nil, err
	}

	recorded, err := rl.Releases(ctx)
	if err != nil {
		return nil, err
	}

	return wire.ReleasesResult{Releases: recorded}, nil
}

// beginShadow records a new shadow-table migration, unconfirmed, inside the open transaction.
func (s *server) beginShadow(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.ShadowStateParams](params)
	if err != nil {
		return nil, err
	}

	store, err := s.shadows(p.Conn, p.Store)
	if err != nil {
		return nil, err
	}

	return struct{}{}, store.BeginShadow(ctx, p.State)
}

// saveShadow records how far one shadow-table migration got, inside the open transaction.
func (s *server) saveShadow(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.ShadowStateParams](params)
	if err != nil {
		return nil, err
	}

	store, err := s.shadows(p.Conn, p.Store)
	if err != nil {
		return nil, err
	}

	return struct{}{}, store.SaveShadow(ctx, p.State)
}

// confirmShadow records that the cutover of one shadow-table migration is confirmed.
func (s *server) confirmShadow(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.VersionParams](params)
	if err != nil {
		return nil, err
	}

	store, err := s.shadows(p.Conn, p.Store)
	if err != nil {
		return nil, err
	}

	return struct{}{}, store.ConfirmShadow(ctx, p.Version)
}

// shadowStates returns every shadow-table state recorded.
func (s *server) shadowStates(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.StoreRef](params)
	if err != nil {
		return nil, err
	}

	store, err := s.shadows(p.Conn, p.Store)
	if err != nil {
		return nil, err
	}

	states, err := store.ShadowStates(ctx)
	if err != nil {
		return nil, err
	}

	return wire.ShadowStatesResult{States: states}, nil
}

// clearShadow removes the record of one shadow-table migration.
func (s *server) clearShadow(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.VersionParams](params)
	if err != nil {
		return nil, err
	}

	store, err := s.shadows(p.Conn, p.Store)
	if err != nil {
		return nil, err
	}

	return struct{}{}, store.ClearShadow(ctx, p.Version)
}

// checkpointer resolves a store and asserts it remembers checkpoints.
func (s *server) checkpointer(connHandle, name string) (history.Checkpointer, error) {
	store, err := s.store(connHandle, name)
	if err != nil {
		return nil, err
	}

	cp, ok := store.(history.Checkpointer)
	if !ok {
		return nil, notImplemented("Checkpointer")
	}

	return cp, nil
}

// releaser resolves a store and asserts it remembers releases.
func (s *server) releaser(connHandle, name string) (history.Releaser, error) {
	store, err := s.store(connHandle, name)
	if err != nil {
		return nil, err
	}

	rl, ok := store.(history.Releaser)
	if !ok {
		return nil, notImplemented("Releaser")
	}

	return rl, nil
}

// shadows resolves a store and asserts it remembers shadow-table migrations.
func (s *server) shadows(connHandle, name string) (history.Shadows, error) {
	store, err := s.store(connHandle, name)
	if err != nil {
		return nil, err
	}

	sh, ok := store.(history.Shadows)
	if !ok {
		return nil, notImplemented("Shadows")
	}

	return sh, nil
}

// recordsOf renders every history record for the wire.
func recordsOf(records []history.Record) []wire.Record {
	out := make([]wire.Record, len(records))
	for i, r := range records {
		out[i] = wire.RecordOf(r)
	}

	return out
}

package serve

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/tosunlab/migr/internal/capture"
	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/driver/wire"
)

// shadowRoutes are the shadow-table methods and the change-stream methods.
func (s *server) shadowRoutes() map[string]routeFunc {
	return map[string]routeFunc{
		wire.MethodShadows:           s.shadowsOf,
		wire.MethodAdmits:            s.admits,
		wire.MethodCreateShadow:      s.createShadow,
		wire.MethodCopyChunk:         s.copyChunk,
		wire.MethodApplyChanges:      s.applyChanges,
		wire.MethodCutover:           s.cutover,
		wire.MethodDropShadow:        s.dropShadow,
		wire.MethodDropRetired:       s.dropRetired,
		wire.MethodStreamNext:        s.streamNext,
		wire.MethodStreamAcknowledge: s.streamAcknowledge,
		wire.MethodStreamClose:       s.streamClose,
		wire.MethodStreamDrop:        s.streamDrop,
	}
}

// shadower resolves a session and asserts it changes a table through a shadow copy.
func (s *server) shadower(connHandle string) (driver.Shadower, error) {
	entry, err := s.conn(connHandle)
	if err != nil {
		return nil, err
	}

	shadower, ok := entry.conn.(driver.Shadower)
	if !ok {
		return nil, notImplemented("Shadower")
	}

	return shadower, nil
}

// shadowsOf reports why an operation cannot be performed through a shadow table, and nil where it can.
func (s *server) shadowsOf(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.OpParams](params)
	if err != nil {
		return nil, err
	}

	shadower, err := s.shadower(p.Conn)
	if err != nil {
		return nil, err
	}

	op, err := wire.DecodeOp(p.Op)
	if err != nil {
		return nil, err
	}

	return struct{}{}, shadower.Shadows(op)
}

// admits reports why a table cannot be changed through a shadow here, and nil where it can.
func (s *server) admits(ctx context.Context, params json.RawMessage) (any, error) {
	shadower, shadow, err := s.shadowOp(params)
	if err != nil {
		return nil, err
	}

	return struct{}{}, shadower.Admits(ctx, shadow)
}

// createShadow returns the statements creating the shadow, already carrying the operations.
func (s *server) createShadow(ctx context.Context, params json.RawMessage) (any, error) {
	shadower, shadow, err := s.shadowOp(params)
	if err != nil {
		return nil, err
	}

	stmts, err := shadower.CreateShadow(ctx, shadow)
	if err != nil {
		return nil, err
	}

	return wire.StatementsResult{Statements: stmts}, nil
}

// copyChunk copies the rows after a key into the shadow inside the open transaction.
func (s *server) copyChunk(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.CopyChunkParams](params)
	if err != nil {
		return nil, err
	}

	shadower, err := s.shadower(p.Conn)
	if err != nil {
		return nil, err
	}

	shadow, err := p.Shadow.Value()
	if err != nil {
		return nil, err
	}

	sliced, err := shadower.CopyChunk(ctx, shadow, wire.Strings(p.After), p.Rows)
	if err != nil {
		return nil, err
	}

	return wire.SlicedResult{Sliced: wire.SlicedOf(sliced)}, nil
}

// applyChanges writes captured changes to the shadow inside the open transaction.
func (s *server) applyChanges(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.ApplyChangesParams](params)
	if err != nil {
		return nil, err
	}

	shadower, err := s.shadower(p.Conn)
	if err != nil {
		return nil, err
	}

	shadow, err := p.Shadow.Value()
	if err != nil {
		return nil, err
	}

	return struct{}{}, shadower.ApplyChanges(ctx, shadow, wire.ChangeValues(p.Changes))
}

// cutover swaps the shadow in, catching it up under the lock through the host's callback.
func (s *server) cutover(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.CutoverParams](params)
	if err != nil {
		return nil, err
	}

	shadower, err := s.shadower(p.Conn)
	if err != nil {
		return nil, err
	}

	shadow, err := p.Shadow.Value()
	if err != nil {
		return nil, err
	}

	return struct{}{}, shadower.Cutover(ctx, shadow, s.catchUp(p.CatchUp))
}

// catchUp returns the callback that asks the host to apply every change the log holds, under the lock.
func (s *server) catchUp(id string) driver.CatchUp {
	return func(ctx context.Context) error {
		_, err := s.peer.Call(ctx, wire.MethodCatchUp, wire.CatchUpParams{CatchUp: id})

		return err
	}
}

// dropShadow returns the statements dropping the shadow, which are nothing where it does not exist.
func (s *server) dropShadow(_ context.Context, params json.RawMessage) (any, error) {
	shadower, shadow, err := s.shadowOp(params)
	if err != nil {
		return nil, err
	}

	stmts, err := shadower.DropShadow(shadow)
	if err != nil {
		return nil, err
	}

	return wire.StatementsResult{Statements: stmts}, nil
}

// dropRetired returns the statements dropping the retired original, which are nothing where it is gone.
func (s *server) dropRetired(_ context.Context, params json.RawMessage) (any, error) {
	shadower, shadow, err := s.shadowOp(params)
	if err != nil {
		return nil, err
	}

	stmts, err := shadower.DropRetired(shadow)
	if err != nil {
		return nil, err
	}

	return wire.StatementsResult{Statements: stmts}, nil
}

// shadowOp resolves the shadower and decodes the shadow description a method acts on.
func (s *server) shadowOp(params json.RawMessage) (driver.Shadower, driver.Shadow, error) {
	p, err := decode[wire.ShadowParams](params)
	if err != nil {
		return nil, driver.Shadow{}, err
	}

	shadower, err := s.shadower(p.Conn)
	if err != nil {
		return nil, driver.Shadow{}, err
	}

	shadow, err := p.Shadow.Value()
	if err != nil {
		return nil, driver.Shadow{}, err
	}

	return shadower, shadow, nil
}

// stream resolves a change-stream handle, or reports one this plugin does not hold.
func (s *server) stream(handle string) (capture.Stream, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	stream := s.streams[handle]
	if stream == nil {
		return nil, fmt.Errorf("unknown stream handle %q", handle)
	}

	return stream, nil
}

// streamNext returns the changes committed since the last call.
func (s *server) streamNext(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.StreamParams](params)
	if err != nil {
		return nil, err
	}

	stream, err := s.stream(p.Stream)
	if err != nil {
		return nil, err
	}

	batch, err := stream.Next(ctx)
	if err != nil {
		return nil, err
	}

	return wire.BatchResult{Batch: wire.BatchOf(batch)}, nil
}

// streamAcknowledge records every change before a position as applied.
func (s *server) streamAcknowledge(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.AcknowledgeParams](params)
	if err != nil {
		return nil, err
	}

	stream, err := s.stream(p.Stream)
	if err != nil {
		return nil, err
	}

	return struct{}{}, stream.Acknowledge(ctx, p.Through)
}

// streamClose stops reading and keeps the server-side resource, and is nothing where it is gone.
func (s *server) streamClose(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.StreamParams](params)
	if err != nil {
		return nil, err
	}

	stream, held := s.takeStream(p.Stream)
	if !held {
		return struct{}{}, nil
	}

	return struct{}{}, stream.Close(ctx)
}

// streamDrop stops reading and releases the server-side resource, and is nothing where it is gone.
func (s *server) streamDrop(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.StreamParams](params)
	if err != nil {
		return nil, err
	}

	stream, held := s.takeStream(p.Stream)
	if !held {
		return struct{}{}, nil
	}

	return struct{}{}, stream.Drop(ctx)
}

// takeStream removes a stream handle and returns it, and whether this plugin still held it.
func (s *server) takeStream(handle string) (capture.Stream, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	stream := s.streams[handle]
	if stream == nil {
		return nil, false
	}

	delete(s.streams, handle)

	return stream, true
}

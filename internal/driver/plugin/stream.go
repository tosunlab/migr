package plugin

import (
	"context"
	"sync"

	"github.com/tosunlab/migr/internal/capture"
	"github.com/tosunlab/migr/internal/driver/wire"
)

// stream is one change stream served by the plugin, addressed by an opaque handle on one peer.
type stream struct {
	// p is the proxy the stream's calls go through.
	p *proxy
	// peer is the channel the stream was opened on, so a handle is refused after a restart.
	peer *wire.Peer
	// handle is the stream's opaque id on the plugin.
	handle string
	// start is the position the stream began reading at, read once at Capture.
	start capture.Position
	// closeOnce ensures the stream is finished exactly once.
	closeOnce sync.Once
}

// newStream builds a change-stream proxy over an opened stream handle, its peer and its start position.
func newStream(p *proxy, peer *wire.Peer, handle string, start capture.Position) *stream {
	return &stream{p: p, peer: peer, handle: handle, start: start}
}

// call makes one RPC on the stream's own peer, refusing the handle after a plugin restart.
func (s *stream) call(ctx context.Context, method string, params, result any) error {
	return s.p.callOn(ctx, s.peer, method, params, result)
}

// Start returns the position the stream began reading at.
func (s *stream) Start() capture.Position {
	return s.start
}

// Next returns the changes committed since the last call.
func (s *stream) Next(ctx context.Context) (capture.Batch, error) {
	var res wire.BatchResult
	if err := s.call(ctx, wire.MethodStreamNext, wire.StreamParams{Stream: s.handle}, &res); err != nil {
		return capture.Batch{}, err
	}

	return res.Batch.Value(), nil
}

// Acknowledge says every change before a position is recorded as applied.
func (s *stream) Acknowledge(ctx context.Context, through capture.Position) error {
	return s.call(ctx, wire.MethodStreamAcknowledge, wire.AcknowledgeParams{Stream: s.handle, Through: through}, nil)
}

// Close stops reading and keeps the server-side resource.
func (s *stream) Close(ctx context.Context) error {
	return s.finish(ctx, wire.MethodStreamClose)
}

// Drop stops reading and releases the server-side resource.
func (s *stream) Drop(ctx context.Context) error {
	return s.finish(ctx, wire.MethodStreamDrop)
}

// finish ends the stream once, by the named method, which keeps the plugin running for the proxy's life.
func (s *stream) finish(ctx context.Context, method string) error {
	var err error

	s.closeOnce.Do(func() {
		err = s.call(ctx, method, wire.StreamParams{Stream: s.handle}, nil)
	})

	return err
}

// compile-time proof that the stream proxy is a change stream.
var _ capture.Stream = (*stream)(nil)

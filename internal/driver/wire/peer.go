package wire

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

// DefaultCancelGrace is how long a canceled call waits for the plugin's reply before the group is killed.
const DefaultCancelGrace = 5 * time.Second

// Protocol is the JSON-RPC version every message on this channel carries.
const Protocol = "2.0"

// CancelMethod is the notification either side sends to abandon an in-flight request by id.
const CancelMethod = "$/cancel"

// Code is a JSON-RPC error code, reserved or in the application band.
type Code int

// The reserved codes, used as JSON-RPC 2.0 defines them, and the two this protocol assigns.
const (
	CodeParse          Code = -32700
	CodeInvalidRequest Code = -32600
	CodeMethodNotFound Code = -32601
	CodeInvalidParams  Code = -32602
	CodeInternal       Code = -32603
	CodeCanceled       Code = -32030
	CodeDriver         Code = -32000
)

// RPCError is a JSON-RPC error object, whose data carries the encoded driver error where it has one.
type RPCError struct {
	Code    Code            `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// Error renders the error's message, so an RPCError is itself an error for a handler to return.
func (e *RPCError) Error() string {
	return e.Message
}

// envelope is the on-wire shape of every message, classified on decode by which members are present.
type envelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *int64          `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// cancelParams names the request a $/cancel abandons.
type cancelParams struct {
	ID int64 `json:"id"`
}

// Handler serves one incoming request, returning its result bytes or the error to answer it with.
type Handler func(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, *RPCError)

// Notifier handles one incoming notification other than $/cancel, such as host.log.
type Notifier func(method string, params json.RawMessage)

// result is one answer traveling back to a waiting Call.
type result struct {
	body json.RawMessage
	err  *RPCError
}

// Peer is one end of the bidirectional channel: it serves incoming requests and makes its own.
type Peer struct {
	r        *frameReader
	w        *frameWriter
	handler  Handler
	notifier Notifier

	mu       sync.Mutex
	nextID   int64
	pending  map[int64]chan result
	inflight map[int64]context.CancelFunc
	closed   bool
	closeErr error

	done chan struct{}
	wg   sync.WaitGroup

	// cancelGrace is how long await waits for a reply after $/cancel before killing the plugin.
	cancelGrace time.Duration
	// kill ends the plugin's process group when a canceled request is never answered, and is nil on the plugin side.
	kill func()
}

// Orphaned reports a canceled call whose late success reply lets the caller release what it created.
type Orphaned struct {
	// Cause is the caller's context error, which the call ultimately fails with.
	Cause error
	// Body is the late success reply's result bytes, from which a handle is read to release it.
	Body json.RawMessage
}

// Error reports the cancellation cause, so an Orphaned reads as the cancellation it stands for.
func (o *Orphaned) Error() string {
	return o.Cause.Error()
}

// Unwrap exposes the cancellation cause, so errors.Is finds context.Canceled through an Orphaned.
func (o *Orphaned) Unwrap() error {
	return o.Cause
}

// NewPeer builds a peer over r and w, serving incoming requests with handler and notifications with notifier.
func NewPeer(r io.Reader, w io.Writer, handler Handler, notifier Notifier) *Peer {
	return &Peer{
		r:           newFrameReader(r),
		w:           newFrameWriter(w),
		handler:     handler,
		notifier:    notifier,
		pending:     make(map[int64]chan result),
		inflight:    make(map[int64]context.CancelFunc),
		done:        make(chan struct{}),
		cancelGrace: DefaultCancelGrace,
	}
}

// Stopped reports whether the peer's reader has ended, so a caller can drop a dead channel.
func (p *Peer) Stopped() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

// SetCancellation sets how long a canceled call waits for a reply and what kills the plugin if none comes.
func (p *Peer) SetCancellation(grace time.Duration, kill func()) {
	if grace > 0 {
		p.cancelGrace = grace
	}

	p.kill = kill
}

// Run reads and dispatches messages until the channel ends, returning why it ended.
func (p *Peer) Run(ctx context.Context) error {
	for {
		line, err := p.r.read()
		if err != nil {
			return p.stop(ctx, err)
		}

		var env envelope
		if jsonErr := json.Unmarshal(line, &env); jsonErr != nil {
			p.sendParseError(jsonErr)

			return p.stop(ctx, fmt.Errorf("decoding a protocol line: %w", jsonErr))
		}

		p.dispatch(ctx, env)
	}
}

// dispatch routes one decoded message to a handler, a notification, or a waiting Call.
func (p *Peer) dispatch(ctx context.Context, env envelope) {
	switch {
	case env.Method == CancelMethod:
		p.cancel(env.Params)
	case env.Method != "" && env.ID != nil:
		p.serve(ctx, *env.ID, env.Method, env.Params)
	case env.Method != "":
		p.notify(env.Method, env.Params)
	default:
		p.deliver(env)
	}
}

// serve answers one incoming request on its own goroutine, so a long one never blocks the reader.
func (p *Peer) serve(ctx context.Context, id int64, method string, params json.RawMessage) {
	reqCtx, cancel := context.WithCancel(ctx)

	p.mu.Lock()
	p.inflight[id] = cancel
	p.mu.Unlock()

	p.wg.Add(1)

	go func() {
		defer p.wg.Done()
		defer cancel()

		body, rpcErr := p.handler(reqCtx, method, params)

		p.mu.Lock()
		delete(p.inflight, id)
		p.mu.Unlock()

		p.respond(id, body, rpcErr)
	}()
}

// notify hands one incoming notification to the notifier, where one was registered.
func (p *Peer) notify(method string, params json.RawMessage) {
	if p.notifier != nil {
		p.notifier(method, params)
	}
}

// cancel abandons the in-flight request a $/cancel names, ignoring one already answered.
func (p *Peer) cancel(params json.RawMessage) {
	var c cancelParams
	if err := json.Unmarshal(params, &c); err != nil {
		return
	}

	p.mu.Lock()
	cancel := p.inflight[c.ID]
	p.mu.Unlock()

	if cancel != nil {
		cancel()
	}
}

// deliver hands a response to the Call waiting on its id, dropping one nobody waits on.
func (p *Peer) deliver(env envelope) {
	if env.ID == nil {
		return
	}

	p.mu.Lock()
	ch := p.pending[*env.ID]
	p.mu.Unlock()

	if ch != nil {
		ch <- result{body: env.Result, err: env.Error}
	}
}

// Call makes one request and waits for its answer, sending $/cancel if ctx ends first.
func (p *Peer) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	encoded, err := encodeParams(params)
	if err != nil {
		return nil, err
	}

	id, ch, err := p.register()
	if err != nil {
		return nil, err
	}

	defer p.unregister(id)

	if err := p.send(envelope{JSONRPC: Protocol, ID: &id, Method: method, Params: encoded}); err != nil {
		return nil, err
	}

	return p.await(ctx, id, ch)
}

// await blocks for the response, the peer's end, or ctx, abandoning the request on ctx.
func (p *Peer) await(ctx context.Context, id int64, ch chan result) (json.RawMessage, error) {
	select {
	case res := <-ch:
		if res.err != nil {
			return nil, res.err
		}

		return res.body, nil
	case <-ctx.Done():
		return p.abandon(id, ch, ctx.Err())
	case <-p.done:
		return nil, p.closeErr
	}
}

// abandon sends $/cancel, waits the grace, kills the plugin if none comes, and returns a late success as an Orphaned.
func (p *Peer) abandon(id int64, ch chan result, cause error) (json.RawMessage, error) {
	p.sendCancel(id)

	timer := time.NewTimer(p.cancelGrace)
	defer timer.Stop()

	select {
	case res := <-ch:
		if res.err == nil && len(res.body) > 0 {
			return nil, &Orphaned{Cause: cause, Body: res.body}
		}

		return nil, cause
	case <-p.done:
		return nil, cause
	case <-timer.C:
		if p.kill != nil {
			p.kill()
		}

		return nil, cause
	}
}

// Notify sends one notification, which carries no id and awaits no response.
func (p *Peer) Notify(method string, params any) error {
	encoded, err := encodeParams(params)
	if err != nil {
		return err
	}

	return p.send(envelope{JSONRPC: Protocol, Method: method, Params: encoded})
}

// register reserves an id and a mailbox for one outgoing call, refusing one on a closed peer.
func (p *Peer) register() (int64, chan result, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.closed {
		return 0, nil, p.closeErr
	}

	p.nextID++
	id := p.nextID
	ch := make(chan result, 1)
	p.pending[id] = ch

	return id, ch, nil
}

// unregister forgets one call's mailbox, so a late response is dropped rather than delivered.
func (p *Peer) unregister(id int64) {
	p.mu.Lock()
	delete(p.pending, id)
	p.mu.Unlock()
}

// respond writes one request's answer, a result or the error it failed with.
func (p *Peer) respond(id int64, body json.RawMessage, rpcErr *RPCError) {
	if rpcErr != nil {
		_ = p.send(envelope{JSONRPC: Protocol, ID: &id, Error: rpcErr})

		return
	}

	if len(body) == 0 {
		body = json.RawMessage("{}")
	}

	_ = p.send(envelope{JSONRPC: Protocol, ID: &id, Result: body})
}

// sendCancel notifies the peer that a request is abandoned, best effort.
func (p *Peer) sendCancel(id int64) {
	_ = p.Notify(CancelMethod, cancelParams{ID: id})
}

// sendParseError writes the one best-effort error a line that could not be framed earns.
func (p *Peer) sendParseError(cause error) {
	_ = p.send(envelope{JSONRPC: Protocol, Error: &RPCError{Code: CodeParse, Message: cause.Error()}})
}

// send marshals and writes one envelope as a single framed line.
func (p *Peer) send(env envelope) error {
	env.JSONRPC = Protocol

	encoded, err := json.Marshal(env)
	if err != nil {
		return fmt.Errorf("encoding a protocol message: %w", err)
	}

	return p.w.write(encoded)
}

// stop ends the peer, failing every waiting call, and reports the cause unless it was a clean end.
func (p *Peer) stop(_ context.Context, cause error) error {
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		p.closeErr = cause
		close(p.done)
	}

	for _, cancel := range p.inflight {
		cancel()
	}

	p.mu.Unlock()

	if errors.Is(cause, io.EOF) {
		return nil
	}

	return cause
}

// encodeParams marshals a params or result value, treating a nil value as an empty object.
func encodeParams(v any) (json.RawMessage, error) {
	if v == nil {
		return json.RawMessage("{}"), nil
	}

	encoded, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("encoding protocol params: %w", err)
	}

	return encoded, nil
}

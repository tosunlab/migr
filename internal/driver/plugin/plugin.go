package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tosunlab/migr/internal/capture"
	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/driver/wire"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/remedy"
)

// Name is the name this driver is registered under, which migr.yaml names as driver: plugin.
const Name = "plugin"

// handshakeTimeout bounds the wait from a plugin's start to its initialize result.
const handshakeTimeout = 30 * time.Second

// shutdownGrace bounds the wait for a plugin to answer shutdown before its group is killed.
const shutdownGrace = 5 * time.Second

// cancelGrace bounds the wait for a canceled call's reply before the plugin's group is killed.
const cancelGrace = 5 * time.Second

// errClosed marks a call made after the proxy was closed, which never restarts the plugin.
var errClosed = errors.New("the driver plugin has been closed")

// transport is one open channel to a plugin: what to read, what to write, and how to stop it.
type transport struct {
	// reader is the plugin's stdout, carrying its protocol messages.
	reader io.Reader
	// writer is the plugin's stdin, carrying the host's protocol messages.
	writer io.Writer
	// stop ends the plugin gracefully: close its stdin, let it exit, then kill its group.
	stop func() error
	// kill ends the plugin at once, SIGKILLing its group without the exit grace.
	kill func() error
}

// dialFunc opens one channel to a plugin, by starting a subprocess or by connecting a pipe in a test.
type dialFunc func(ctx context.Context) (*transport, error)

// proxy is a driver.Driver whose calls are RPCs to a plugin subprocess that lives as long as the proxy.
type proxy struct {
	// opts are the settings the plugin's own driver is constructed from at the handshake.
	opts driver.Options
	// path is the resolved plugin binary, named in a death remedy.
	path string
	// dial opens the channel to the plugin, lazily on first use.
	dial dialFunc
	// stderr keeps the plugin's last log lines, for the error a death reports.
	stderr *ring
	// name is "plugin" until the handshake, then the name the plugin reported; read without the lock.
	name atomic.Value
	// log is where the plugin's stderr and host.log lines go, so they honor the command's logger.
	log atomic.Pointer[slog.Logger]

	// baseCtx bounds the calls a command makes without a context of its own, so an interrupt reaches them.
	baseCtx context.Context
	// baseCancel ends baseCtx, on Close and when a bound command context is canceled.
	baseCancel context.CancelFunc

	// mu guards everything the lifecycle touches.
	mu sync.Mutex
	// peer is the open channel, and is nil before the first use and after Close.
	peer *wire.Peer
	// stop ends the current channel gracefully, and is nil when there is none.
	stop func() error
	// kill ends the current channel at once, and is nil when there is none.
	kill func() error
	// runCancel ends the lifetime context the reader and the subprocess share, and is nil when there is none.
	runCancel context.CancelFunc
	// closed reports a proxy Close has ended, after which no call restarts the plugin.
	closed bool
	// fault is the first transport failure a method that cannot return one met, surfaced at Close.
	fault error
	// lexicon is the plugin's dialect, read at the handshake.
	lexicon driver.Lexicon
	// driverIfaces are the driver-level optional interfaces the plugin reported.
	driverIfaces map[string]bool
	// catchUps maps a callback id to the engine closure a Cutover runs under its lock.
	catchUps map[string]driver.CatchUp
	// seq numbers callback ids for this proxy's life.
	seq int64
}

// New builds the plugin proxy from the settings resolved out of migr.yaml, refusing a bad plugin path.
func New(opts driver.Options) (driver.Driver, error) {
	path, err := resolvePlugin(opts.Plugin, opts.Dir)
	if err != nil {
		return nil, err
	}

	p := newProxy(opts, path)
	p.dial = p.processDialer()

	return p, nil
}

// newProxy builds a proxy with no channel open, which a caller gives a dialer before first use.
func newProxy(opts driver.Options, path string) *proxy {
	baseCtx, baseCancel := context.WithCancel(context.Background())

	p := &proxy{
		opts:       opts,
		path:       path,
		stderr:     newRing(),
		baseCtx:    baseCtx,
		baseCancel: baseCancel,
		catchUps:   make(map[string]driver.CatchUp),
	}
	p.name.Store(Name)

	return p
}

// Bind ties the calls the proxy makes without a caller's context to ctx, so an interrupt reaches them.
func (p *proxy) Bind(ctx context.Context) {
	go func() {
		select {
		case <-ctx.Done():
			p.baseCancel()
		case <-p.baseCtx.Done():
		}
	}()
}

// SetLogger directs the plugin's stderr and host.log lines to lg, so they honor the command's logger.
func (p *proxy) SetLogger(lg *slog.Logger) {
	if lg != nil {
		p.log.Store(lg)
	}
}

// logger returns the command's logger where one was set, and the default otherwise.
func (p *proxy) logger() *slog.Logger {
	if lg := p.log.Load(); lg != nil {
		return lg
	}

	return slog.Default()
}

// base returns the context the proxy's own no-context calls run under, interruptible at command end.
func (p *proxy) base() context.Context {
	return p.baseCtx
}

// ResolvedName starts the plugin if needed and reports the name it gave, so offline flows name it as connected ones do.
func (p *proxy) ResolvedName(ctx context.Context) string {
	if _, err := p.started(ctx); err != nil {
		p.note(err)
	}

	return p.Name()
}

// Name reports the plugin's name once it has started, and the registered name until then.
func (p *proxy) Name() string {
	name, _ := p.name.Load().(string)

	return name
}

// Compile turns one operation into statements, starting the plugin if it is not running.
func (p *proxy) Compile(op ir.Operation) ([]driver.Statement, error) {
	encoded, err := wire.EncodeOp(op)
	if err != nil {
		return nil, err
	}

	var res wire.StatementsResult
	if err := p.call(p.base(), wire.MethodCompile, wire.CompileParams{Op: encoded}, &res); err != nil {
		return nil, err
	}

	return res.Statements, nil
}

// Open connects a session, and reports everything that session answers without further I/O.
func (p *proxy) Open(ctx context.Context, dsn string) (driver.Conn, error) {
	var res wire.OpenResult

	err := p.callCreate(ctx, wire.MethodOpen, wire.OpenParams{DSN: dsn}, &res, func(outliving context.Context, body json.RawMessage) {
		var orphan wire.OpenResult
		if json.Unmarshal(body, &orphan) == nil && orphan.Conn != "" {
			_ = p.call(outliving, wire.MethodCloseConn, wire.LockParams{Conn: orphan.Conn}, nil)
		}
	})
	if err != nil {
		return nil, err
	}

	peer, err := p.started(ctx)
	if err != nil {
		return nil, err
	}

	return newConn(p, peer, res)
}

// Capture opens a change stream on a connection of its own and reports where it began.
func (p *proxy) Capture(ctx context.Context, dsn string, req capture.Request) (capture.Stream, error) {
	var res wire.CaptureResult

	err := p.callCreate(ctx, wire.MethodCapture, wire.CaptureParams{DSN: dsn, Request: req}, &res, func(outliving context.Context, body json.RawMessage) {
		var orphan wire.CaptureResult
		if json.Unmarshal(body, &orphan) == nil && orphan.Stream != "" {
			_ = p.call(outliving, wire.MethodStreamDrop, wire.StreamParams{Stream: orphan.Stream}, nil)
		}
	})
	if err != nil {
		return nil, err
	}

	peer, err := p.started(ctx)
	if err != nil {
		return nil, err
	}

	return newStream(p, peer, res.Stream, res.Start), nil
}

// Lexicon reports the plugin's dialect, starting it if it is not running.
func (p *proxy) Lexicon() driver.Lexicon {
	if _, err := p.started(p.base()); err != nil {
		p.note(err)

		return driver.StandardLexicon
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	return p.lexicon
}

// ScratchDSN names a throwaway database inside a directory, where the plugin can.
func (p *proxy) ScratchDSN(dir string) string {
	var res wire.ScratchDSNResult
	if err := p.call(p.base(), wire.MethodScratchDSN, wire.ScratchDSNParams{Dir: dir}, &res); err != nil {
		p.note(err)

		return ""
	}

	return res.DSN
}

// CompileChunk renders the statements one chunk of a data operation is, without a session.
func (p *proxy) CompileChunk(op ir.Operation, key []string) ([]driver.Statement, error) {
	encoded, err := wire.EncodeOp(op)
	if err != nil {
		return nil, err
	}

	var res wire.StatementsResult
	if err := p.call(p.base(), wire.MethodCompileChunk, wire.CompileChunkParams{Op: encoded, Key: key}, &res); err != nil {
		return nil, err
	}

	return res.Statements, nil
}

// Declares reports whether the plugin's driver implements the named optional driver interface.
func (p *proxy) Declares(name string) bool {
	if _, err := p.started(p.base()); err != nil {
		p.note(err)

		return false
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	return p.driverIfaces[name]
}

// Close ends the plugin: a live one is asked to shut down and let exit, a dead one is killed at once.
func (p *proxy) Close(ctx context.Context) error {
	p.mu.Lock()
	peer, stop, kill, runCancel := p.peer, p.stop, p.kill, p.runCancel
	wasClosed, fault := p.closed, p.fault
	p.peer, p.stop, p.kill, p.runCancel, p.closed = nil, nil, nil, nil, true
	p.mu.Unlock()

	p.baseCancel()

	if wasClosed || peer == nil {
		return fault
	}

	var stopErr error

	if peer.Stopped() {
		ender := kill
		if ender == nil {
			ender = stop
		}

		if ender != nil {
			stopErr = ender()
		}
	} else {
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownGrace)
		_, _ = peer.Call(shutdownCtx, wire.MethodShutdown, struct{}{})
		cancel()

		if stop != nil {
			stopErr = stop()
		}
	}

	if runCancel != nil {
		runCancel()
	}

	return errors.Join(fault, stopErr)
}

// note records the first transport failure a method that cannot return an error met, so Close reports it.
func (p *proxy) note(err error) {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return
	}

	p.mu.Lock()
	if p.fault == nil {
		p.fault = err
	}
	p.mu.Unlock()
}

// call makes one RPC with no owner handle, starting the plugin if it is not running.
func (p *proxy) call(ctx context.Context, method string, params, result any) error {
	return p.callOn(ctx, nil, method, params, result)
}

// callOn makes one RPC for a handle owned by a given peer, refusing a handle a restart has invalidated.
func (p *proxy) callOn(ctx context.Context, owner *wire.Peer, method string, params, result any) error {
	peer, err := p.started(ctx)
	if err != nil {
		return err
	}

	if owner != nil && peer != owner {
		return p.restarted()
	}

	raw, err := peer.Call(ctx, method, params)
	if err != nil {
		if peer.Stopped() {
			p.drop(peer)
		}

		return p.fromCallError(err)
	}

	if result == nil {
		return nil
	}

	if err := json.Unmarshal(raw, result); err != nil {
		return fmt.Errorf("decoding the %s result: %w", method, err)
	}

	return nil
}

// callCreate makes a resource-creating RPC, releasing what a canceled call created once the reply confirms it.
func (p *proxy) callCreate(ctx context.Context, method string, params, result any,
	release func(outliving context.Context, body json.RawMessage)) error {
	peer, err := p.started(ctx)
	if err != nil {
		return err
	}

	raw, err := peer.Call(ctx, method, params)
	if err != nil {
		var orphan *wire.Orphaned
		if errors.As(err, &orphan) && release != nil {
			release(context.WithoutCancel(ctx), orphan.Body)
		}

		if peer.Stopped() {
			p.drop(peer)
		}

		return p.fromCallError(err)
	}

	if err := json.Unmarshal(raw, result); err != nil {
		return fmt.Errorf("decoding the %s result: %w", method, err)
	}

	return nil
}

// fromCallError turns a failed call into a driver error, a cancellation, or a plugin death.
func (p *proxy) fromCallError(err error) error {
	var orphan *wire.Orphaned
	if errors.As(err, &orphan) {
		return orphan.Cause
	}

	var rpcErr *wire.RPCError
	if errors.As(err, &rpcErr) {
		if rpcErr.Code == wire.CodeMethodNotFound {
			return p.unsupportedMethod(rpcErr)
		}

		return wire.ErrorFrom(rpcErr)
	}

	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, errClosed) {
		return err
	}

	return p.died(err)
}

// unsupportedMethod reports a request the plugin does not implement, naming the plugin rather than the DSN.
func (p *proxy) unsupportedMethod(rpcErr *wire.RPCError) error {
	return remedy.With(
		fmt.Errorf("the %q driver plugin does not implement %s", p.Name(), rpcErr.Message),
		"the plugin is older than this build of migr; rebuild or upgrade the plugin, or pin a matching migr")
}

// restarted reports a call on a handle the plugin no longer holds because it restarted after a death.
func (p *proxy) restarted() error {
	return remedy.With(
		fmt.Errorf("the %q driver plugin restarted, so a handle from before it died is no longer valid", p.Name()),
		"rerun the command; this handle cannot be used across a plugin restart")
}

// started returns the open channel, starting the plugin under the lock on first use.
func (p *proxy) started(ctx context.Context) (*wire.Peer, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.closed {
		return nil, errClosed
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if p.peer != nil {
		return p.peer, nil
	}

	return p.startLocked(ctx)
}

// drop forgets a channel once its reader has ended, killing its group so the next call starts fresh.
func (p *proxy) drop(peer *wire.Peer) {
	p.mu.Lock()
	if p.peer != peer {
		p.mu.Unlock()

		return
	}

	ender, runCancel := p.kill, p.runCancel
	if ender == nil {
		ender = p.stop
	}
	p.peer, p.stop, p.kill, p.runCancel = nil, nil, nil, nil
	p.mu.Unlock()

	if runCancel != nil {
		runCancel()
	}

	if ender != nil {
		_ = ender()
	}
}

// startLocked opens the channel, runs its reader, and performs the handshake off any lock a log path needs.
func (p *proxy) startLocked(ctx context.Context) (*wire.Peer, error) {
	lifeCtx, lifeCancel := context.WithCancel(context.Background())

	t, err := p.dial(lifeCtx)
	if err != nil {
		lifeCancel()

		return nil, err
	}

	peer := wire.NewPeer(t.reader, t.writer, p.hostHandle, p.hostNotify)
	peer.SetCancellation(cancelGrace, func() { p.drop(peer) })

	go func() { _ = peer.Run(lifeCtx) }()

	res, err := handshake(ctx, peer, p.opts)
	if err != nil {
		lifeCancel()
		_ = t.kill()

		return nil, p.startError(err)
	}

	p.peer, p.stop, p.kill, p.runCancel = peer, t.stop, t.kill, lifeCancel
	p.lexicon, p.driverIfaces = res.Lexicon, toSet(res.Interfaces)
	p.name.Store(res.Name)

	return peer, nil
}

// startError reports a plugin that would not complete its handshake, naming it and what to do.
func (p *proxy) startError(cause error) error {
	tail := p.stderr.tail()
	base := fmt.Errorf("the driver plugin at %s did not start", p.path)

	if tail != "" {
		base = fmt.Errorf("%w; last plugin output: %s", base, tail)
	}

	return remedy.With(fmt.Errorf("%w: %w", base, cause),
		"run the plugin binary by hand to see why it fails, and check plugin and plugin_args in migr.yaml")
}

// handshake negotiates the protocol version and learns the plugin's name, dialect and interfaces.
func handshake(ctx context.Context, peer *wire.Peer, opts driver.Options) (wire.InitializeResult, error) {
	hctx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()

	params := wire.InitializeParams{ProtocolVersions: []int{wire.Version}, Options: forwarded(opts)}

	raw, err := peer.Call(hctx, wire.MethodInitialize, params)
	if err != nil {
		var rpcErr *wire.RPCError
		if errors.As(err, &rpcErr) {
			return wire.InitializeResult{}, wire.ErrorFrom(rpcErr)
		}

		return wire.InitializeResult{}, err
	}

	var res wire.InitializeResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return wire.InitializeResult{}, fmt.Errorf("decoding the handshake result: %w", err)
	}

	if res.ProtocolVersion != wire.Version {
		return wire.InitializeResult{}, fmt.Errorf("the plugin chose protocol version %d, which this build does not speak",
			res.ProtocolVersion)
	}

	return res, nil
}

// forwarded strips the plugin settings from the options a plugin is handed, since it starts no plugin.
func forwarded(opts driver.Options) driver.Options {
	opts.Plugin = ""
	opts.PluginArgs = nil

	return opts
}

// hostHandle serves the one callback the plugin makes while a request of its own is open.
func (p *proxy) hostHandle(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, *wire.RPCError) {
	if method != wire.MethodCatchUp {
		return nil, &wire.RPCError{Code: wire.CodeMethodNotFound, Message: "unknown host method " + method}
	}

	var cp wire.CatchUpParams
	if err := json.Unmarshal(params, &cp); err != nil {
		return nil, &wire.RPCError{Code: wire.CodeInvalidParams, Message: err.Error()}
	}

	cb := p.lookupCatchUp(cp.CatchUp)
	if cb == nil {
		return nil, &wire.RPCError{Code: wire.CodeInternal, Message: "unknown catch-up callback " + cp.CatchUp}
	}

	if err := cb(ctx); err != nil {
		return nil, wire.ToRPCError(ctx, err)
	}

	return json.RawMessage("{}"), nil
}

// hostNotify records a plugin's structured log line through the command's logger, honoring its level and fields.
func (p *proxy) hostNotify(method string, params json.RawMessage) {
	if method != wire.MethodLog {
		return
	}

	var lp wire.LogParams
	if err := json.Unmarshal(params, &lp); err != nil {
		return
	}

	attrs := make([]any, 0, 2+2*len(lp.Fields))
	attrs = append(attrs, "plugin", p.Name())

	for k, v := range lp.Fields {
		attrs = append(attrs, k, v)
	}

	p.logger().Log(context.Background(), slogLevel(lp.Level), clip(lp.Message), attrs...)
}

// slogLevel maps a plugin's log level name to a slog level, defaulting to info for an unknown one.
func slogLevel(level string) slog.Level {
	switch level {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// registerCatchUp stores one Cutover's catch-up closure under an id the plugin echoes back.
func (p *proxy) registerCatchUp(cb driver.CatchUp) string {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.seq++
	id := "cb" + strconv.FormatInt(p.seq, 10)
	p.catchUps[id] = cb

	return id
}

// lookupCatchUp returns the closure an id names, and nil for one it does not.
func (p *proxy) lookupCatchUp(id string) driver.CatchUp {
	p.mu.Lock()
	defer p.mu.Unlock()

	return p.catchUps[id]
}

// unregisterCatchUp forgets a Cutover's closure once it has returned.
func (p *proxy) unregisterCatchUp(id string) {
	p.mu.Lock()
	delete(p.catchUps, id)
	p.mu.Unlock()
}

// died reports a plugin that stopped responding mid-call, naming it and what to do next.
func (p *proxy) died(cause error) error {
	base := fmt.Errorf("the %q driver plugin stopped responding", p.Name())

	if tail := p.stderr.tail(); tail != "" {
		base = fmt.Errorf("%w; last plugin output: %s", base, tail)
	}

	return remedy.With(fmt.Errorf("%w: %w", base, cause),
		fmt.Sprintf("run the plugin at %s by hand to see why it exits, and check plugin and plugin_args in migr.yaml", p.path))
}

// toSet renders a list of interface names as a membership set.
func toSet(names []string) map[string]bool {
	set := make(map[string]bool, len(names))
	for _, name := range names {
		set[name] = true
	}

	return set
}

// compile-time proof that the proxy is a driver and every optional driver-level interface.
var (
	_ driver.Driver        = (*proxy)(nil)
	_ driver.Lexer         = (*proxy)(nil)
	_ driver.Scratcher     = (*proxy)(nil)
	_ driver.ChunkCompiler = (*proxy)(nil)
	_ driver.Declarer      = (*proxy)(nil)
)

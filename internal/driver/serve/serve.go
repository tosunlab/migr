package serve

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"sync"

	"github.com/tosunlab/migr/internal/capability"
	"github.com/tosunlab/migr/internal/capture"
	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/driver/wire"
)

// errUnknownMethod marks a method this protocol version does not define, answered method-not-found.
var errUnknownMethod = errors.New("method not found")

// errRollback is the sentinel a parked transaction's work returns so the real Transact rolls it back.
var errRollback = errors.New("the host asked for a rollback")

// Main runs a plugin over stdin and stdout until the channel ends, and is a plugin binary's whole main.
func Main(newDriver driver.Constructor) error {
	return Serve(context.Background(), os.Stdin, os.Stdout, newDriver)
}

// Serve runs the plugin protocol over one reader and writer until the channel ends.
func Serve(ctx context.Context, in io.Reader, out io.Writer, newDriver driver.Constructor) error {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	s := &server{
		newDriver: newDriver,
		nonce:     newNonce(),
		conns:     make(map[string]*connEntry),
		txs:       make(map[string]*txEntry),
		locks:     make(map[string]driver.Unlock),
		streams:   make(map[string]capture.Stream),
	}

	s.peer = wire.NewPeer(in, out, s.handle, nil)

	return s.peer.Run(runCtx)
}

// server holds the one driver a plugin serves and the handles the host addresses its state by.
type server struct {
	// newDriver builds the real driver from the options the handshake carries.
	newDriver driver.Constructor
	// nonce prefixes every handle so one from a previous process cannot address a resource in this one.
	nonce string
	// peer is the channel this server reads requests from and sends its callbacks on.
	peer *wire.Peer

	// mu guards the driver and every handle table against concurrent requests.
	mu sync.Mutex
	// drv is the driver the handshake built, and is nil until initialize has run.
	drv driver.Driver
	// conns maps a handle to one open session.
	conns map[string]*connEntry
	// txs maps a handle to one open transaction and the goroutine running it.
	txs map[string]*txEntry
	// locks maps a handle to one migration-lock release.
	locks map[string]driver.Unlock
	// streams maps a handle to one open change stream.
	streams map[string]capture.Stream
	// seq numbers handles so each is unique for this plugin's life.
	seq int64
}

// connEntry is one open session and the context its transactions run under.
type connEntry struct {
	// conn is the session itself.
	conn driver.Conn
	// ctx lives as long as the session, so a parked transaction unwinds when the session closes.
	ctx context.Context
	// cancel ends ctx when the session closes.
	cancel context.CancelFunc
	// closed reports the real session has been closed, after which only its pure answers remain.
	closed bool
}

// newNonce returns a short random prefix unique to this plugin process, so handles never collide across restarts.
func newNonce() string {
	var buf [6]byte
	//nolint:forbidigo // a per-process handle nonce needs entropy and is not a planning path (CLAUDE.md §8).
	if _, err := rand.Read(buf[:]); err != nil {
		return strconv.FormatInt(int64(os.Getpid()), 36)
	}

	return hex.EncodeToString(buf[:])
}

// handleFor numbers one handle of a kind, prefixed by this process's nonce; the caller holds s.mu.
func (s *server) handleFor(kind string) string {
	s.seq++

	return s.nonce + "-" + kind + strconv.FormatInt(s.seq, 10)
}

// txEntry is one transaction the host drives: its session and the parked goroutine running Transact.
type txEntry struct {
	// conn is the session the transaction is open on.
	conn *connEntry
	// finish carries the host's commit-or-rollback decision to the parked work.
	finish chan bool
	// done carries the real Transact's return value back to Conn.End.
	done chan error
}

// handle serves one incoming request, mapping its result or its failure onto a JSON-RPC answer.
func (s *server) handle(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, *wire.RPCError) {
	result, err := s.route(ctx, method, params)
	if err != nil {
		return nil, s.rpcError(ctx, err)
	}

	encoded, marshalErr := json.Marshal(result)
	if marshalErr != nil {
		return nil, &wire.RPCError{Code: wire.CodeInternal, Message: marshalErr.Error()}
	}

	if len(encoded) > wire.MaxResult {
		return nil, wire.ToRPCError(ctx, &resultTooLarge{method: method, size: len(encoded)})
	}

	return encoded, nil
}

// resultTooLarge is the driver error an over-budget result answers with, so the one call fails cleanly.
type resultTooLarge struct {
	method string
	size   int
}

// Error names the method and the size that put its result over the protocol's per-message budget.
func (e *resultTooLarge) Error() string {
	return fmt.Sprintf("the %s result is %d bytes, over the %d-byte protocol message limit", e.method, e.size, wire.MaxLine)
}

// Next says how to keep a result within the budget, which wire.EncodeError carries to the host as the remedy.
func (e *resultTooLarge) Next() string {
	return "have the migration read fewer or smaller values per call; one protocol message cannot exceed the size limit"
}

// rpcError renders a handler failure, as method-not-found for an unknown method and a driver error otherwise.
func (s *server) rpcError(ctx context.Context, err error) *wire.RPCError {
	if errors.Is(err, errUnknownMethod) {
		return &wire.RPCError{Code: wire.CodeMethodNotFound, Message: err.Error()}
	}

	return wire.ToRPCError(ctx, err)
}

// route dispatches one method to its handler, or reports it as one this version does not define.
func (s *server) route(ctx context.Context, method string, params json.RawMessage) (any, error) {
	if handler, ok := s.sessionRoutes()[method]; ok {
		return handler(ctx, params)
	}

	if handler, ok := s.connRoutes()[method]; ok {
		return handler(ctx, params)
	}

	if handler, ok := s.storeRoutes()[method]; ok {
		return handler(ctx, params)
	}

	if handler, ok := s.shadowRoutes()[method]; ok {
		return handler(ctx, params)
	}

	return nil, fmt.Errorf("%w: %q", errUnknownMethod, method)
}

// routeFunc is one method's handler, decoding its params and producing its result.
type routeFunc func(ctx context.Context, params json.RawMessage) (any, error)

// sessionRoutes are the handshake and driver-level methods, which need no session.
func (s *server) sessionRoutes() map[string]routeFunc {
	return map[string]routeFunc{
		wire.MethodInitialize:   s.initialize,
		wire.MethodShutdown:     s.shutdown,
		wire.MethodCompile:      s.compile,
		wire.MethodOpen:         s.open,
		wire.MethodCapture:      s.capture,
		wire.MethodScratchDSN:   s.scratchDSN,
		wire.MethodCompileChunk: s.compileChunk,
	}
}

// initialize builds the real driver from the handshake's options and reports what it is.
func (s *server) initialize(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.InitializeParams](params)
	if err != nil {
		return nil, err
	}

	if !slices.Contains(p.ProtocolVersions, wire.Version) {
		return nil, fmt.Errorf("this plugin speaks protocol version %d, and the host offered %v",
			wire.Version, p.ProtocolVersions)
	}

	d, err := s.newDriver(p.Options)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	s.drv = d
	s.mu.Unlock()

	return wire.InitializeResult{
		ProtocolVersion: wire.Version,
		Name:            d.Name(),
		Interfaces:      driverInterfaces(d),
		Lexicon:         driver.LexiconOf(d),
	}, nil
}

// shutdown answers the host's request to stop, after which the channel's end exits the process.
func (s *server) shutdown(_ context.Context, _ json.RawMessage) (any, error) {
	return struct{}{}, nil
}

// compile turns one operation into statements without a session.
func (s *server) compile(_ context.Context, params json.RawMessage) (any, error) {
	d, err := s.driver()
	if err != nil {
		return nil, err
	}

	p, err := decode[wire.CompileParams](params)
	if err != nil {
		return nil, err
	}

	op, err := wire.DecodeOp(p.Op)
	if err != nil {
		return nil, err
	}

	stmts, err := d.Compile(op)
	if err != nil {
		return nil, err
	}

	return wire.StatementsResult{Statements: stmts}, nil
}

// open connects a session and reports everything the session answers without further I/O.
func (s *server) open(ctx context.Context, params json.RawMessage) (any, error) {
	d, err := s.driver()
	if err != nil {
		return nil, err
	}

	p, err := decode[wire.OpenParams](params)
	if err != nil {
		return nil, err
	}

	conn, err := d.Open(ctx, p.DSN)
	if err != nil {
		return nil, err
	}

	return s.registerConn(conn), nil
}

// registerConn stores a new session under a handle and renders everything it answers from memory.
func (s *server) registerConn(conn driver.Conn) wire.OpenResult {
	//nolint:gosec // G118: cancel is held in connEntry.cancel and invoked by closeConn.
	connCtx, cancel := context.WithCancel(context.Background())
	entry := &connEntry{conn: conn, ctx: connCtx, cancel: cancel}

	s.mu.Lock()
	handle := s.handleFor("c")
	s.conns[handle] = entry
	s.mu.Unlock()

	caps := conn.Capabilities()

	return wire.OpenResult{
		Conn:          handle,
		ServerVersion: conn.ServerVersion(),
		Catalog:       catalogOf(conn),
		Capabilities: capability.Facts{Driver: caps.Driver(), Server: caps.Server(),
			TransactionalDDL: caps.TransactionalDDL(), Capture: caps.Capture()},
		Interfaces: connInterfaces(conn),
		Stores:     wire.StoreInterfaces{History: storeInterfaces(conn.History()), Seeds: storeInterfaces(conn.Seeds())},
	}
}

// capture opens a change stream on a connection of its own and reports where it began.
func (s *server) capture(ctx context.Context, params json.RawMessage) (any, error) {
	d, err := s.driver()
	if err != nil {
		return nil, err
	}

	p, err := decode[wire.CaptureParams](params)
	if err != nil {
		return nil, err
	}

	stream, err := d.Capture(ctx, p.DSN, p.Request)
	if err != nil {
		return nil, err
	}

	handle := s.registerStream(stream)

	return wire.CaptureResult{Stream: handle, Start: stream.Start()}, nil
}

// registerStream stores a new change stream under a handle.
func (s *server) registerStream(stream capture.Stream) string {
	s.mu.Lock()
	defer s.mu.Unlock()

	handle := s.handleFor("s")
	s.streams[handle] = stream

	return handle
}

// scratchDSN names a throwaway database inside a directory, where the driver can.
func (s *server) scratchDSN(_ context.Context, params json.RawMessage) (any, error) {
	d, err := s.driver()
	if err != nil {
		return nil, err
	}

	scratcher, ok := d.(driver.Scratcher)
	if !ok {
		return nil, notImplemented("Scratcher")
	}

	p, err := decode[wire.ScratchDSNParams](params)
	if err != nil {
		return nil, err
	}

	return wire.ScratchDSNResult{DSN: scratcher.ScratchDSN(p.Dir)}, nil
}

// compileChunk renders the statements one chunk of a data operation is, without a session.
func (s *server) compileChunk(_ context.Context, params json.RawMessage) (any, error) {
	d, err := s.driver()
	if err != nil {
		return nil, err
	}

	compiler, ok := d.(driver.ChunkCompiler)
	if !ok {
		return nil, notImplemented("ChunkCompiler")
	}

	p, err := decode[wire.CompileChunkParams](params)
	if err != nil {
		return nil, err
	}

	op, err := wire.DecodeOp(p.Op)
	if err != nil {
		return nil, err
	}

	stmts, err := compiler.CompileChunk(op, p.Key)
	if err != nil {
		return nil, err
	}

	return wire.StatementsResult{Statements: stmts}, nil
}

// driver returns the driver the handshake built, or reports that it has not run.
func (s *server) driver() (driver.Driver, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.drv == nil {
		return nil, errors.New("the session has not been initialized")
	}

	return s.drv, nil
}

// conn resolves a session handle to its entry, or reports a handle this plugin does not hold.
func (s *server) conn(handle string) (*connEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	entry := s.conns[handle]
	if entry == nil {
		return nil, fmt.Errorf("unknown connection handle %q", handle)
	}

	return entry, nil
}

// decode reads one method's params into its own type.
func decode[T any](params json.RawMessage) (T, error) {
	var v T
	if err := json.Unmarshal(params, &v); err != nil {
		return v, fmt.Errorf("decoding request params: %w", err)
	}

	return v, nil
}

// notImplemented reports a declared-only method the real value does not implement.
func notImplemented(name string) error {
	return fmt.Errorf("this driver does not implement %s", name)
}

// catalogOf names the database a session is connected to, and nothing where it names none.
func catalogOf(conn driver.Conn) string {
	if cataloged, ok := conn.(driver.Cataloged); ok {
		return cataloged.Catalog()
	}

	return ""
}

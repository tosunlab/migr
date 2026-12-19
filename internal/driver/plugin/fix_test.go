package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/tosunlab/migr/internal/capability"
	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/driver/wire"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/remedy"
)

// Bug 1: a session's pure answers survive its close, since the plugin lives as long as the proxy now.
func TestAClosedSessionStillResolvesCapabilities(t *testing.T) {
	conn, _ := openFake(t, &fakeDriver{})

	warm := ir.Raw{Driver: "fake", SQL: "warm"}
	cold := ir.Raw{Driver: "fake", SQL: "cold"}

	conn.Capabilities().Resolve(warm)

	if err := conn.Close(context.Background()); err != nil {
		t.Fatalf("closing the session: %v", err)
	}

	if got := conn.Capabilities().Resolve(cold); got.Support() != capability.SupportNative {
		t.Fatalf("a verdict resolved after Close is %s, want native; the plugin did not outlive the session", got.Support())
	}
}

// blockingStop is an exec hook that signals entry, blocks on its context, then signals it has stopped.
func blockingStop() (hook func(ctx context.Context) error, entered, stopped chan struct{}) {
	entered = make(chan struct{})
	stopped = make(chan struct{})

	var once sync.Once

	hook = func(ctx context.Context) error {
		once.Do(func() { close(entered) })
		<-ctx.Done()
		time.Sleep(100 * time.Millisecond)
		close(stopped)

		return ctx.Err()
	}

	return hook, entered, stopped
}

// Bug 2: a canceled call returns only once the plugin has stopped the statement, not the instant ctx ends.
func TestACanceledCallWaitsForThePluginToStop(t *testing.T) {
	hook, entered, stopped := blockingStop()
	conn, _ := openFake(t, &fakeDriver{onExec: hook})

	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan error, 1)
	go func() { done <- conn.Exec(ctx, driver.Statement{SQL: "UPDATE t SET x = 1"}) }()

	<-entered
	cancel()

	err := <-done

	select {
	case <-stopped:
	default:
		t.Fatal("the host returned before the plugin stopped the statement")
	}

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("a canceled Exec returned %v, want context.Canceled", err)
	}
}

// Bug 8: a stderr line longer than the old scanner budget does not stop the host reading later lines.
func TestForwardStderrKeepsReadingPastALongLine(t *testing.T) {
	p, records := capturedProxy(t)

	forward(t, p, strings.Repeat("a", 2<<20)+"\nmarker\n")

	got := records()
	if len(got) != 2 || got[1] != "marker" {
		t.Fatalf("forwardStderr stopped reading after a long line, so the plugin would block on its pipe: %d records", len(got))
	}

	want := strings.Repeat("a", maxLogLine) + "… (2093056 more bytes not logged)"
	if got[0] != want {
		t.Errorf("the long line was logged as %d bytes, want the first %d and a count of the rest", len(got[0]), maxLogLine)
	}
}

// A line cut inside a multi-byte character keeps only whole characters, so the log stays valid UTF-8.
func TestALongStderrLineIsCutOnACharacterBoundary(t *testing.T) {
	p, records := capturedProxy(t)

	forward(t, p, strings.Repeat("€", 2000)+"\r\n")

	got := records()
	if len(got) != 1 {
		t.Fatalf("want one record, got %d", len(got))
	}

	want := strings.Repeat("€", maxLogLine/3) + "… (1905 more bytes not logged)"
	if got[0] != want || !utf8.ValidString(got[0]) {
		t.Errorf("logged %q…, want %d whole characters and a count of the 1905 bytes cut", got[0][:12], maxLogLine/3)
	}
}

// A host.log message is held to the same bound as a stderr line, since either lands in the operator's log.
func TestALongHostLogMessageIsClipped(t *testing.T) {
	p, records := capturedProxy(t)

	params, err := json.Marshal(wire.LogParams{Level: "info", Message: strings.Repeat("b", maxLogLine+10)})
	if err != nil {
		t.Fatalf("encoding the log params: %v", err)
	}

	p.hostNotify(wire.MethodLog, params)

	got := records()
	if want := strings.Repeat("b", maxLogLine) + "… (10 more bytes not logged)"; len(got) != 1 || got[0] != want {
		t.Errorf("host.log message not clipped to %d bytes with a count: %d records", maxLogLine, len(got))
	}
}

// capturedProxy returns a proxy whose log goes to memory, and a func returning each record's message.
func capturedProxy(t *testing.T) (*proxy, func() []string) {
	t.Helper()

	var buf bytes.Buffer

	p := newProxy(driver.Options{}, "x")
	p.SetLogger(slog.New(slog.NewJSONHandler(&buf, nil)))

	return p, func() []string {
		var messages []string

		for line := range strings.Lines(buf.String()) {
			var record struct{ Msg string }
			if err := json.Unmarshal([]byte(line), &record); err != nil {
				t.Fatalf("decoding a log record: %v", err)
			}

			messages = append(messages, record.Msg)
		}

		return messages
	}
}

// forward runs forwardStderr over input to its end, failing the test if it does not finish.
func forward(t *testing.T, p *proxy, input string) {
	t.Helper()

	done := make(chan struct{})
	go func() {
		p.forwardStderr(strings.NewReader(input))
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("forwardStderr hung on a long line")
	}
}

// Bug 10: a host.log line goes through the command's logger, honoring its level and fields.
func TestHostLogGoesThroughTheLogger(t *testing.T) {
	var buf bytes.Buffer

	p := newProxy(driver.Options{}, "x")
	p.name.Store("fakedriver")
	p.SetLogger(slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))

	params, err := json.Marshal(wire.LogParams{Level: "warn", Message: "a structured line", Fields: map[string]string{"table": "users"}})
	if err != nil {
		t.Fatalf("encoding the log params: %v", err)
	}

	p.hostNotify(wire.MethodLog, params)

	out := buf.String()
	if !strings.Contains(out, "a structured line") || !strings.Contains(out, `"table":"users"`) ||
		!strings.Contains(out, `"level":"WARN"`) {
		t.Fatalf("host.log did not go through the logger with its level and fields: %s", out)
	}
}

// Nit: a -32601 from the plugin names the plugin and carries a remedy, not the DSN remedy.
func TestAMethodNotFoundNamesThePlugin(t *testing.T) {
	p := newProxy(driver.Options{}, "x")
	p.name.Store("fakedriver")

	err := p.fromCallError(&wire.RPCError{Code: wire.CodeMethodNotFound, Message: `method not found: "Driver.Open"`})
	if err == nil || !strings.Contains(err.Error(), "fakedriver") {
		t.Fatalf("a method-not-found error does not name the plugin: %v", err)
	}

	if remedy.Of(err) == "" {
		t.Errorf("a method-not-found error carries no remedy: %v", err)
	}
}

// N1: a result over the protocol budget fails that one call with a driver error, leaving the session usable.
func TestAnOversizedResultFailsTheCallNotTheSession(t *testing.T) {
	conn, _ := openFake(t, &fakeDriver{})

	done := make(chan error, 1)
	go func() {
		_, err := conn.Query(context.Background(), driver.Query{SQL: "big"})
		done <- err
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("an oversized result did not fail the call")
		}

		if !strings.Contains(err.Error(), "limit") {
			t.Fatalf("the error does not name the size limit: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("an oversized result hung the call instead of failing it")
	}

	rows, err := conn.Query(context.Background(), driver.Query{SQL: "small"})
	if err != nil {
		t.Fatalf("the session was poisoned by the oversized result: %v", err)
	}

	if len(rows.Values) != 1 {
		t.Errorf("the surviving query returned %d rows, want 1", len(rows.Values))
	}
}

// N2: once the command context is canceled, calls the host makes with no context of its own fail fast.
func TestNoContextCallsFailFastAfterCancellation(t *testing.T) {
	block := make(chan struct{})
	t.Cleanup(func() { close(block) })

	p, _ := fakePlugin(t, &fakeDriver{compileBlock: block})

	cmdCtx, cancel := context.WithCancel(context.Background())
	p.Bind(cmdCtx)

	first := make(chan error, 1)
	go func() {
		_, err := p.Compile(ir.Raw{Driver: "fake", SQL: "1"})
		first <- err
	}()

	time.Sleep(50 * time.Millisecond)
	cancel()
	<-first

	succeeded := make(chan struct{}, 1)
	loopDone := make(chan struct{})

	go func() {
		defer close(loopDone)

		for range 5 {
			if _, err := p.Compile(ir.Raw{Driver: "fake", SQL: "x"}); err == nil {
				select {
				case succeeded <- struct{}{}:
				default:
				}
			}
		}
	}()

	select {
	case <-loopDone:
	case <-time.After(3 * cancelGrace):
		t.Fatal("no-context calls did not fail fast after the command was canceled")
	}

	select {
	case <-succeeded:
		t.Fatal("a Compile after the command was canceled unexpectedly succeeded")
	default:
	}
}

// Nit: Close after a clean session use reports no spurious error.
func TestCloseReportsNoErrorAfterACleanUse(t *testing.T) {
	p, _ := fakePlugin(t, &fakeDriver{})

	conn, err := p.Open(context.Background(), "")
	if err != nil {
		t.Fatalf("opening a session: %v", err)
	}

	if err := conn.Close(context.Background()); err != nil {
		t.Fatalf("closing the session: %v", err)
	}

	if err := p.Close(context.Background()); err != nil {
		t.Errorf("Close after a clean use returned %v, want nil", err)
	}
}

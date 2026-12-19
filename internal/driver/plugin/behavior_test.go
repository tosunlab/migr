package plugin

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/remedy"
)

// openFake opens a session through a proxy serving the given fake driver.
func openFake(t *testing.T, d driver.Driver) (driver.Conn, func()) {
	t.Helper()

	p, crash := fakePlugin(t, d)

	conn, err := p.Open(context.Background(), "")
	if err != nil {
		t.Fatalf("opening a session through the proxy: %v", err)
	}

	return conn, crash
}

// blockingExec returns an exec hook that signals when it is entered and then waits for its context.
func blockingExec() (func(ctx context.Context) error, chan struct{}) {
	entered := make(chan struct{})

	var once sync.Once

	hook := func(ctx context.Context) error {
		once.Do(func() { close(entered) })
		<-ctx.Done()

		return ctx.Err()
	}

	return hook, entered
}

func TestACanceledCallIsAbandonedAndReportsContextCanceled(t *testing.T) {
	hook, entered := blockingExec()
	conn, _ := openFake(t, &fakeDriver{onExec: hook})

	ctx, cancel := context.WithCancel(context.Background())

	result := make(chan error, 1)
	go func() { result <- conn.Exec(ctx, driver.Statement{SQL: "UPDATE t SET x = 1"}) }()

	<-entered
	cancel()

	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("a canceled Exec returned %v, want context.Canceled", err)
	}
}

func TestAPluginThatDiesMidCallFailsThatCallWithARemedy(t *testing.T) {
	hook, entered := blockingExec()
	conn, crash := openFake(t, &fakeDriver{onExec: hook})

	result := make(chan error, 1)
	go func() { result <- conn.Exec(context.Background(), driver.Statement{SQL: "UPDATE t SET x = 1"}) }()

	<-entered
	crash()

	err := <-result
	if err == nil {
		t.Fatal("a call outliving the plugin returned no error")
	}

	if !strings.Contains(err.Error(), "plugin") {
		t.Errorf("the error does not name the plugin: %v", err)
	}

	if remedy.Of(err) == "" {
		t.Errorf("the error carries no remedy: %v", err)
	}
}

func TestTheServerHandlesConcurrentRequestsFromSeveralSessions(t *testing.T) {
	p, _ := fakePlugin(t, &fakeDriver{})

	const sessions = 8

	conns := make([]driver.Conn, sessions)

	for i := range conns {
		conn, err := p.Open(context.Background(), "")
		if err != nil {
			t.Fatalf("opening session %d: %v", i, err)
		}

		conns[i] = conn
	}

	var wg sync.WaitGroup

	errs := make(chan error, sessions)

	for _, conn := range conns {
		wg.Add(1)

		go func(conn driver.Conn) {
			defer wg.Done()

			if _, err := conn.Query(context.Background(), driver.Query{SQL: "SELECT 1"}); err != nil {
				errs <- err
			}
		}(conn)
	}

	wg.Wait()
	close(errs)

	for err := range errs {
		t.Errorf("a concurrent session failed: %v", err)
	}

	for _, conn := range conns {
		_ = conn.Close(context.Background())
	}
}

func TestATransactionCommitsWhenItsWorkSucceeds(t *testing.T) {
	d := &fakeDriver{}
	conn, _ := openFake(t, d)

	err := conn.Transact(context.Background(), func(ctx context.Context) error {
		return conn.Exec(ctx, driver.Statement{SQL: "UPDATE t SET x = 1"})
	})
	if err != nil {
		t.Fatalf("Transact returned %v, want nil", err)
	}

	execInTx, committed, rolledBack := d.session().outcome()
	if !committed || rolledBack || execInTx != 1 {
		t.Errorf("after a committing transaction: execInTx=%d committed=%t rolledBack=%t", execInTx, committed, rolledBack)
	}
}

func TestATransactionRollsBackWhenItsWorkFails(t *testing.T) {
	d := &fakeDriver{}
	conn, _ := openFake(t, d)

	boom := errors.New("the migration failed")

	err := conn.Transact(context.Background(), func(ctx context.Context) error {
		_ = conn.Exec(ctx, driver.Statement{SQL: "UPDATE t SET x = 1"})

		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("Transact returned %v, want the work's error", err)
	}

	execInTx, committed, rolledBack := d.session().outcome()
	if committed || !rolledBack || execInTx != 1 {
		t.Errorf("after a rolled-back transaction: execInTx=%d committed=%t rolledBack=%t", execInTx, committed, rolledBack)
	}
}

func TestCutoverRunsItsCallbackWhileTheRequestIsStillOpen(t *testing.T) {
	conn, _ := openFake(t, &fakeDriver{})

	shadower, ok := driver.As[driver.Shadower](conn)
	if !ok {
		t.Fatal("the proxy session does not declare Shadower for a fake that implements it")
	}

	var readInCallback driver.Rows

	catchUp := func(ctx context.Context) error {
		rows, err := conn.Query(ctx, driver.Query{SQL: "SELECT 1"})
		readInCallback = rows

		return err
	}

	shadow := driver.Shadow{Table: "t", Shadow: "t_new", Retired: "t_old", Key: []string{"id"}}
	if err := shadower.Cutover(context.Background(), shadow, catchUp); err != nil {
		t.Fatalf("Cutover returned %v, want nil", err)
	}

	if len(readInCallback.Columns) != 1 {
		t.Errorf("the catch-up callback read nothing while the cutover was open: %+v", readInCallback)
		t.Log("The plugin's Cutover sends host.CatchUp and blocks; the host's callback then reads")
		t.Log("back into the plugin on the same session. That read answering is the server serving")
		t.Log("a request while one of its own is open, which the two-table rule requires.")
	}
}

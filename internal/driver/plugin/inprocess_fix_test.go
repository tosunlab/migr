package plugin

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/driver/sqlite"
)

// Bug 3: a Transact whose context is already canceled leaves no transaction open, so a later one works.
func TestACanceledTransactLeavesTheSessionUsable(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "app.db")

	p := inProcess(t, sqlite.New, driver.Options{})

	conn, err := p.Open(context.Background(), dsn)
	if err != nil {
		t.Fatalf("opening the first session: %v", err)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	_ = conn.Transact(canceled, func(context.Context) error { return nil })

	if err := conn.Transact(context.Background(), func(c context.Context) error {
		return conn.Exec(c, driver.Statement{SQL: "CREATE TABLE kept (id integer)"})
	}); err != nil {
		t.Fatalf("a transaction after a canceled one failed: %v", err)
	}

	if err := conn.Close(context.Background()); err != nil {
		t.Fatalf("closing the session: %v", err)
	}

	reopened, err := p.Open(context.Background(), dsn)
	if err != nil {
		t.Fatalf("reopening the database: %v", err)
	}

	defer func() { _ = reopened.Close(context.Background()) }()

	rows, err := reopened.Query(context.Background(),
		driver.Query{SQL: "SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'kept'"})
	if err != nil {
		t.Fatalf("reading the schema back: %v", err)
	}

	if len(rows.Values) != 1 {
		t.Fatalf("the table a later transaction created did not persist: %+v", rows.Values)
	}
}

// Bug 6: a handle from before a restart is refused, not silently addressing a resource in the new process.
func TestAHandleIsRefusedAfterAPluginRestart(t *testing.T) {
	p := inProcess(t, sqlite.New, driver.Options{})

	stale, err := p.Open(context.Background(), memory)
	if err != nil {
		t.Fatalf("opening the first session: %v", err)
	}

	p.mu.Lock()
	oldStop := p.stop
	p.peer, p.stop, p.runCancel = nil, nil, nil
	p.mu.Unlock()

	if oldStop != nil {
		_ = oldStop()
	}

	fresh, err := p.Open(context.Background(), memory)
	if err != nil {
		t.Fatalf("opening a session after the restart: %v", err)
	}

	defer func() { _ = fresh.Close(context.Background()) }()

	err = stale.Exec(context.Background(), driver.Statement{SQL: "CREATE TABLE wrong (id integer)"})
	if err == nil || !strings.Contains(err.Error(), "restarted") {
		t.Fatalf("a handle from before the restart was not refused: %v", err)
	}
}

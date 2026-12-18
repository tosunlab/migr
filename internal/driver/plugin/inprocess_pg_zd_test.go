//go:build zerodowntime

package plugin

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/tosunlab/migr/internal/capture"
	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/driver/postgres"
	zerodowntime "github.com/tosunlab/migr/test/conformance/zerodowntime"
)

// pgZDDSN reaches the PostgreSQL 17 server, which permits log-based capture (wal_level=logical).
const pgZDDSN = "postgres://migr:migr@127.0.0.1:25417/migr?sslmode=disable"

// pgQuote renders a PostgreSQL identifier.
func pgQuote(name string) string {
	return `"` + name + `"`
}

// pgPool is a fixed set of client connections, each lent to one query at a time, as an application's would be.
type pgPool struct {
	// free holds every connection not lent out.
	free chan *pgx.Conn
}

// newPGPool connects size connections, closed when the test ends.
func newPGPool(t *testing.T, dsn string, size int) *pgPool {
	t.Helper()

	p := &pgPool{free: make(chan *pgx.Conn, size)}

	for range size {
		conn, err := pgx.Connect(t.Context(), dsn)
		if err != nil {
			t.Fatalf("connecting the load: %v", err)
		}

		t.Cleanup(func() { _ = conn.Close(context.WithoutCancel(t.Context())) })
		p.free <- conn
	}

	return p
}

// with lends one connection to work and takes it back.
func (p *pgPool) with(ctx context.Context, work func(*pgx.Conn) error) error {
	var conn *pgx.Conn

	select {
	case conn = <-p.free:
	case <-ctx.Done():
		return ctx.Err()
	}

	defer func() { p.free <- conn }()

	return work(conn)
}

// exec runs one statement on a lent connection.
func (p *pgPool) exec(ctx context.Context, sql string, args ...any) error {
	return p.with(ctx, func(conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, sql, args...)

		return err
	})
}

// pgLoad is the zero-downtime suite's load spelled for PostgreSQL, through connections of its own.
type pgLoad struct {
	// pool is what every client query goes through.
	pool *pgPool
}

// Seed fills a table with keyed rows whose pad is wide enough that a rewrite of them is slow.
func (l pgLoad) Seed(ctx context.Context, table string, rows int) error {
	return l.pool.exec(ctx, "INSERT INTO "+pgQuote(table)+" (id, n, label, pad) SELECT i, i, 'row ' || i, "+
		"repeat(md5(i::text), 6) FROM generate_series(1, $1::int) AS i", rows)
}

// Read reads one row by its key.
func (l pgLoad) Read(ctx context.Context, table string, key int64) error {
	return l.pool.with(ctx, func(conn *pgx.Conn) error {
		var n int64

		err := conn.QueryRow(ctx, "SELECT n FROM "+pgQuote(table)+" WHERE id = $1", key).Scan(&n)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}

		return err
	})
}

// Write updates one row's n by its key.
func (l pgLoad) Write(ctx context.Context, table string, key int64) error {
	return l.pool.exec(ctx, "UPDATE "+pgQuote(table)+" SET n = n + 1 WHERE id = $1", key)
}

// View is a view's body over a table's key and n.
func (pgLoad) View(table string) string {
	return "SELECT id, n FROM " + pgQuote(table)
}

// Raw is a statement that changes nothing.
func (pgLoad) Raw() string {
	return "SELECT 1"
}

// Draw takes the next value of a sequence, so a writer exercises it while a migration changes it.
func (l pgLoad) Draw(ctx context.Context, sequence string) error {
	return l.pool.exec(ctx, "SELECT nextval($1)", sequence)
}

// Drop drops each named view, table, sequence or extension where it exists, and the enum types migr owned.
func (l pgLoad) Drop(ctx context.Context, tables ...string) error {
	for _, name := range tables {
		for _, kind := range []string{"VIEW", "SEQUENCE", "TABLE", "EXTENSION"} {
			if err := l.pool.exec(ctx, "DROP "+kind+" IF EXISTS "+pgQuote(name)+" CASCADE"); err != nil &&
				!pgHasCode(err, "42809") {
				return err
			}
		}
	}

	return l.pool.exec(ctx, pgDropOwnedEnumsSQL)
}

// pgDropOwnedEnumsSQL drops every enum type migr marked its own in the namespace, which a table drop leaves behind.
const pgDropOwnedEnumsSQL = `DO $$
DECLARE r record;
BEGIN
  FOR r IN SELECT t.typname FROM pg_type t JOIN pg_namespace n ON n.oid = t.typnamespace
           WHERE n.nspname = current_schema() AND t.typtype = 'e'
             AND coalesce(obj_description(t.oid, 'pg_type'), '') = 'migr: owned enum'
  LOOP
    BEGIN
      EXECUTE 'DROP TYPE IF EXISTS ' || quote_ident(r.typname);
    EXCEPTION WHEN dependent_objects_still_exist THEN NULL;
    END;
  END LOOP;
END $$;`

// Sum returns the sum of a table's n.
func (l pgLoad) Sum(ctx context.Context, table string) (int64, error) {
	var sum int64

	err := l.pool.with(ctx, func(conn *pgx.Conn) error {
		return conn.QueryRow(ctx, "SELECT coalesce(sum(n), 0)::bigint FROM "+pgQuote(table)).Scan(&sum)
	})

	return sum, err
}

// Gone reports a query that named a table, column or sequence that is no longer there.
func (pgLoad) Gone(err error) bool {
	return pgHasCode(err, "42P01") || pgHasCode(err, "42703") || pgDroppedMidQuery(err)
}

// pgDroppedMidQuery reports a relation dropped between a draw resolving its name and opening it.
func pgDroppedMidQuery(err error) bool {
	var server *pgconn.PgError

	return errors.As(err, &server) && server.Code == "XX000" &&
		strings.Contains(server.Message, "could not open relation")
}

// pgHasCode reports a server error carrying one SQLSTATE.
func pgHasCode(err error, code string) bool {
	var server *pgconn.PgError

	return errors.As(err, &server) && server.Code == code
}

func TestEveryOperationKeepsItsLockPromiseUnderLoadOnPostgres(t *testing.T) {
	dsn := pgZDDSN
	if override := os.Getenv("MIGR_TEST_PG17_DSN"); override != "" {
		dsn = override
	}

	pool := newPGPool(t, dsn, 16)

	driverProxy := inProcess(t, postgres.New, driver.Options{})

	s := zerodowntime.Suite{
		Driver:    driverProxy,
		Load:      pgLoad{pool: pool},
		Prefix:    "zdp",
		Extension: "pgcrypto",
		Open: func(t *testing.T, historyTable string) driver.Conn {
			return pgZDOpen(t, dsn, historyTable)
		},
	}

	if pgZDOpen(t, dsn, "zdp_probe").Capabilities().Capture().Permitted {
		s.Capture = func(ctx context.Context, req capture.Request) (capture.Stream, error) {
			return driverProxy.Capture(ctx, dsn, req)
		}
	}

	s.Run(t)

	t.Log("The proxy drives the whole zero-downtime suite against PostgreSQL 17, so the change")
	t.Log("stream and Shadower.Cutover's host.CatchUp callback cross the protocol: Driver.Capture,")
	t.Log("Stream.Next/Acknowledge/Drop, and a cutover that catches up through a host callback while")
	t.Log("its request is still open.")
}

// pgZDOpen opens a session through a proxy recording its runs in a history table, closed when the test ends.
func pgZDOpen(t *testing.T, dsn, historyTable string) driver.Conn {
	t.Helper()

	wait, err := zerodowntime.LockWait()
	if err != nil {
		t.Fatal(err)
	}

	p := inProcess(t, postgres.New, driver.Options{HistoryTable: historyTable, StatementLockWait: wait})

	conn, err := p.Open(t.Context(), dsn)
	if err != nil {
		t.Fatalf("Open: %v\n\nBring PostgreSQL 17 up first (docker compose up -d postgres17).", err)
	}

	t.Cleanup(func() { _ = conn.Close(context.WithoutCancel(t.Context())) })

	return conn
}

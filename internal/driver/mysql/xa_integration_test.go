//go:build integration

package mysql

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/capture"
	"github.com/tosunlab/migr/internal/driver"
)

// xaServers are the binary-log servers no replica follows: mysql80's replica filters by database and stops for good at any XA transaction it reads (error 3898).
var xaServers = []server{shadowServers[1], mariadbBinlog}

func TestAnXATransactionReachesTheStreamOnlyWhereItCommits(t *testing.T) {
	for _, s := range xaServers {
		t.Run(s.name, func(t *testing.T) {
			opts := driver.Options{HistoryTable: uniqueName(t)}

			d, err := New(opts)
			if err != nil {
				t.Fatalf("New: %v", err)
			}

			c := openServer(t, s, opts)
			table := "xa" + digestOf(t.Name())
			other := table + "_other"

			drop(t.Context(), c, table, other)
			dropLater(t, c, table, other)
			exec(t, c, "CREATE TABLE "+quote(table)+" (id int PRIMARY KEY)")
			exec(t, c, "CREATE TABLE "+quote(other)+" (id int PRIMARY KEY)")

			stream, err := d.Capture(t.Context(), s.dsnFor(),
				capture.Request{Name: "migr_xa_" + digestOf(t.Name()), Tables: []string{table}})
			if err != nil {
				t.Fatalf("Capture: %v", err)
			}

			t.Cleanup(func() { _ = stream.Close(context.WithoutCancel(t.Context())) })

			xa := xaSession(t, s)

			xa("XA START 'other'", "INSERT INTO "+quote(other)+" VALUES (1)", "XA END 'other'",
				"XA PREPARE 'other'", "XA COMMIT 'other'")

			if batch, err := stream.Next(t.Context()); err != nil || len(batch.Changes) != 0 {
				t.Fatalf("a two-phase XA on another table handed over %d changes (%v), want none", len(batch.Changes), err)
			}

			xa("XA START 'one'", "INSERT INTO "+quote(table)+" VALUES (1)", "XA END 'one'",
				"XA COMMIT 'one' ONE PHASE")

			if batch, err := stream.Next(t.Context()); err != nil || len(batch.Changes) != 1 {
				t.Fatalf("a one-phase XA on the table handed over %d changes (%v), want its row", len(batch.Changes), err)
			}

			xa("XA START 'rolled'", "INSERT INTO "+quote(table)+" VALUES (2)", "XA END 'rolled'",
				"XA PREPARE 'rolled'", "XA ROLLBACK 'rolled'")

			batch, err := stream.Next(t.Context())
			if err == nil || !strings.Contains(err.Error(), "XA transaction") {
				t.Errorf("a two-phase XA on the table, then rolled back, handed over %d changes (%v), want the refusal",
					len(batch.Changes), err)
				t.Log("The row was handed over at XA END, so the copy held a row the rollback took back out")
				t.Log("of the table.")
			}
		})
	}
}

// xaSession returns a function running statements in order on one connection, as an XA transaction needs.
func xaSession(t *testing.T, s server) func(statements ...string) {
	t.Helper()

	pool, err := sql.Open("mysql", s.dsnFor())
	if err != nil {
		t.Fatalf("opening a pool: %v", err)
	}

	t.Cleanup(func() { _ = pool.Close() })

	conn, err := pool.Conn(t.Context())
	if err != nil {
		t.Fatalf("taking a connection: %v", err)
	}

	t.Cleanup(func() { _ = conn.Close() })

	return func(statements ...string) {
		t.Helper()

		for _, statement := range statements {
			if _, err := conn.ExecContext(t.Context(), statement); err != nil {
				t.Fatalf("%s: %v", statement, err)
			}
		}
	}
}

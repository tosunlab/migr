//go:build integration

package postgres

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/tosunlab/migr/internal/capture"
	"github.com/tosunlab/migr/internal/driver"
)

// asyncWriters and asyncRows are the load a stream is read under: one row per transaction, committed without waiting for a flush.
const (
	asyncWriters = 8
	asyncRows    = 5000
)

// streamDrainBound is how long a stream may take to hand over every committed row once the writers stop.
const streamDrainBound = 10 * time.Second

// asyncWrite inserts rows into a table, one per transaction, under synchronous_commit = off.
func asyncWrite(ctx context.Context, dsn, schema, table string, writer int) error {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return err
	}

	defer conn.Close(context.WithoutCancel(ctx))

	if _, err := conn.Exec(ctx, "SET synchronous_commit = off"); err != nil {
		return err
	}

	insert := "INSERT INTO " + quote(schema) + "." + quote(table) + " (id) VALUES ($1)"

	for i := range asyncRows {
		if _, err := conn.Exec(ctx, insert, writer*asyncRows+i); err != nil {
			return fmt.Errorf("writer %d, row %d: %w", writer, i, err)
		}
	}

	return nil
}

// drain reads a stream until every row it is owed has arrived or the bound passes, returning the ids it read.
func drain(ctx context.Context, stream capture.Stream, seen map[string]bool, owed int) error {
	for len(seen) < owed {
		batch, err := stream.Next(ctx)
		if err != nil {
			return err
		}

		for _, change := range batch.Changes {
			if change.Kind == capture.Insert {
				seen[*change.Row[0]] = true
			}
		}

		if err := stream.Acknowledge(ctx, batch.Through); err != nil {
			return err
		}
	}

	return nil
}

func TestAStreamUnderAsynchronousCommitsLosesNoCommittedRow(t *testing.T) {
	dsn := dsnFor(servers[logicalServer].env, servers[logicalServer].dsn)
	schema := scratchSchema(t, dsn)
	session := historyIn(t, dsn, schema)
	table := "fl" + digestOf(t.Name())

	exec(t, session, "CREATE TABLE "+quote(table)+" (id bigint PRIMARY KEY)")

	d, err := New(driver.Options{Schema: schema, HistoryTable: historyTable})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	stream, err := d.Capture(t.Context(), dsn, capture.Request{Name: "migr_flush_" + digestOf(t.Name()),
		Schema: schema, Tables: []string{table}})
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}

	t.Cleanup(func() {
		if err := stream.Drop(context.WithoutCancel(t.Context())); err != nil {
			t.Errorf("Drop: %v", err)
		}
	})

	var (
		wg     sync.WaitGroup
		failed = make(chan error, asyncWriters)
	)

	for writer := range asyncWriters {
		wg.Go(func() { failed <- asyncWrite(t.Context(), dsn, schema, table, writer) })
	}

	seen := map[string]bool{}

	readCtx, stop := context.WithCancel(t.Context())
	reading := make(chan error, 1)

	go func() { reading <- drain(readCtx, stream, seen, asyncWriters*asyncRows) }()

	wg.Wait()
	close(failed)

	for err := range failed {
		if err != nil {
			stop()
			t.Fatalf("a writer failed: %v", err)
		}
	}

	select {
	case err := <-reading:
		stop()

		if err != nil {
			t.Fatalf("reading the stream: %v", err)
		}
	case <-time.After(streamDrainBound):
		stop()

		if err := <-reading; err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("reading the stream: %v", err)
		}

		t.Fatalf("the stream handed over %d of %d committed rows within %s: the rest were passed over",
			len(seen), asyncWriters*asyncRows, streamDrainBound)
	}
}

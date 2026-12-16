//go:build integration

package postgres

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/capture"
	"github.com/tosunlab/migr/internal/driver"
)

// described renders a change as its kind and every column it carries, NULL spelled out.
func described(change capture.Change) string {
	parts := make([]string, 0, len(change.Columns))

	for i, column := range change.Columns {
		value := "NULL"
		if change.Row[i] != nil {
			value = *change.Row[i]
		}

		parts = append(parts, column+"="+value)
	}

	return string(change.Kind) + " " + strings.Join(parts, ",")
}

func TestAFullReplicaIdentityRowHoldingNullIsUpdatedAndDeletedByItsPrimaryKey(t *testing.T) {
	dsn := dsnFor(servers[logicalServer].env, servers[logicalServer].dsn)
	schema := scratchSchema(t, dsn)
	session := historyIn(t, dsn, schema)
	table := "ri" + digestOf(t.Name())

	exec(t, session, "CREATE TABLE "+quote(table)+" (id bigint PRIMARY KEY, note text)")
	exec(t, session, "ALTER TABLE "+quote(table)+" REPLICA IDENTITY FULL")

	d, err := New(driver.Options{Schema: schema, HistoryTable: historyTable})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	stream, err := d.Capture(t.Context(), dsn, capture.Request{Name: "migr_ri_" + digestOf(t.Name()),
		Schema: schema, Tables: []string{table}})
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}

	t.Cleanup(func() {
		if err := stream.Drop(context.WithoutCancel(t.Context())); err != nil {
			t.Errorf("Drop: %v", err)
		}
	})

	for _, statement := range []string{
		"INSERT INTO " + quote(table) + " VALUES (1, NULL), (2, NULL), (3, NULL)",
		"UPDATE " + quote(table) + " SET note = 'kept-key' WHERE id = 1",
		"UPDATE " + quote(table) + " SET id = 20 WHERE id = 2",
		"DELETE FROM " + quote(table) + " WHERE id = 3",
	} {
		exec(t, session, statement)
	}

	var got []string

	for {
		batch, err := stream.Next(t.Context())
		if err != nil {
			t.Fatalf("Next: %v", err)
		}

		if len(batch.Changes) == 0 {
			break
		}

		for _, change := range batch.Changes {
			got = append(got, described(change))
		}
	}

	want := []string{
		"insert id=1,note=NULL", "insert id=2,note=NULL", "insert id=3,note=NULL",
		"update id=1,note=kept-key",
		"delete id=2", "update id=20,note=NULL",
		"delete id=3",
	}

	if !slices.Equal(got, want) {
		t.Errorf("the stream read\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
		t.Log("Under REPLICA IDENTITY FULL pgoutput flags every column as the key and sends the whole")
		t.Log("old row with every update and delete. The shadow is matched on its primary key, so a")
		t.Log("delete carries that key alone, and an update that kept its key deletes nothing.")
	}
}

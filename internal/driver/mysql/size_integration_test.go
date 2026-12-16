//go:build integration

package mysql

import (
	"context"
	"errors"
	"testing"
)

func TestTableSizeIsTheTablespaceFileAndFollowsATableThroughARename(t *testing.T) {
	const original, retired = "migr_size_original", "migr_size_retired"

	eachServer(t, func(t *testing.T, s server, c *mysqlConn) {
		run := func(statement string) {
			t.Helper()

			if _, err := c.runner().ExecContext(context.WithoutCancel(t.Context()), statement); err != nil {
				t.Fatalf("%s: %v", statement, err)
			}
		}

		dropBoth := func() { run("DROP TABLE IF EXISTS migr_size_original, migr_size_retired") }
		dropBoth()
		t.Cleanup(dropBoth)

		run("CREATE TABLE migr_size_original (id bigint PRIMARY KEY, pad text)")
		run("INSERT INTO migr_size_original (id, pad) WITH RECURSIVE seq (n) AS " +
			"(SELECT 1 UNION ALL SELECT n + 1 FROM seq WHERE n < 900) SELECT n, REPEAT('x', 2000) FROM seq")

		before, found, err := c.TableSize(t.Context(), original)
		if err != nil || !found || before < 900*2000 {
			t.Fatalf("a table holding 1.8 MB of rows reads as %d bytes (found %v, %v); information_schema.TABLES "+
				"reads 16 KB here, InnoDB's statistics not yet recalculated", before, found, err)
		}

		run("RENAME TABLE migr_size_original TO migr_size_retired")

		after, found, err := c.TableSize(t.Context(), retired)
		if err != nil || !found || after != before {
			t.Errorf("renamed as a cutover retires it, the table reads as %d bytes (found %v, %v), want %d",
				after, found, err, before)
		}

		if _, found, err := c.TableSize(t.Context(), original); err != nil || found {
			t.Errorf("a name no table holds any more reads as found (%v)", err)
		}

		_, found, err = openUnprivileged(t, s).(*mysqlConn).TableSize(t.Context(), retired)
		if !found || !errors.Is(err, ErrSizeHidden) {
			t.Errorf("without PROCESS the size reads as found=%v, %v; want the table found and its size hidden",
				found, err)
		}
	})
}

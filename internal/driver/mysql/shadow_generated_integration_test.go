//go:build integration

package mysql

import (
	"context"
	"testing"

	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/ir"
)

func TestAShadowCopiesATableWithGeneratedColumnsRecomputingThem(t *testing.T) {
	eachServer(t, func(t *testing.T, s server, c *mysqlConn) {
		table := uniqueName(t) + "_g"
		shadow := "_" + table + "_new"

		dropLater(t, c, table, shadow)
		drop(t.Context(), c, table, shadow)

		exec(t, c, "CREATE TABLE "+quote(table)+" (id bigint NOT NULL PRIMARY KEY, n int NOT NULL, "+
			"nd bigint GENERATED ALWAYS AS (n * 2) STORED, "+
			"nu varchar(40) GENERATED ALWAYS AS (concat('r', n)) VIRTUAL) DEFAULT CHARSET="+
			characterSet+" COLLATE="+collation)
		exec(t, c, "INSERT INTO "+quote(table)+" (id, n) VALUES (1, 10), (2, 20), (3, 30)")

		sh := driver.Shadow{Table: table, Shadow: shadow, Retired: "_" + table + "_old",
			Key: []string{"id"}, Ops: ir.Operations{ir.AddColumn{Table: table,
				Column: ir.Column{Name: "extra", Type: liveType(t, "int32"), Nullable: true}}}}

		stmts, err := c.CreateShadow(t.Context(), sh)
		if err != nil {
			t.Fatalf("CreateShadow on a table with generated columns: %v", err)
		}

		for _, stmt := range stmts {
			if err := c.Exec(t.Context(), stmt); err != nil {
				t.Fatalf("a shadow-creation statement was refused:\n%s\n%v", stmt.SQL, err)
			}
		}

		copyAllChunks(t, c, sh)

		matched := read(t, c, "SELECT count(*) FROM "+quote(shadow)+" s JOIN "+quote(table)+" t "+
			"ON s.id = t.id AND s.n = t.n AND s.nd = t.nd AND s.nu = t.nu")
		if len(matched) != 1 || matched[0] != "3" {
			t.Errorf("the shadow did not recompute the generated columns for every row: %v", matched)
			t.Log("The copy writes the base columns only, skipping the generated ones, which the")
			t.Log("shadow recomputes from the copied base. A mismatch means the copy wrote into a")
			t.Log("generated column or left one uncomputed.")
		}
	})
}

// copyAllChunks copies every row into the shadow inside one transaction, paging by the key.
func copyAllChunks(t *testing.T, c *mysqlConn, sh driver.Shadow) {
	t.Helper()

	if err := c.Transact(t.Context(), func(ctx context.Context) error {
		var after []string

		for {
			sliced, err := c.CopyChunk(ctx, sh, after, 1000)
			if err != nil {
				return err
			}

			if sliced.Done {
				return nil
			}

			after = sliced.Last
		}
	}); err != nil {
		t.Fatalf("copying the table into its shadow: %v", err)
	}
}

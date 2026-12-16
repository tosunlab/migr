//go:build integration

package postgres

import (
	"context"
	"testing"

	"github.com/tosunlab/migr/internal/driver"
)

func TestTableSizeFollowsATableThroughARenameAndReportsNoneWhereItIsGone(t *testing.T) {
	const original, retired = "migr_size_original", "migr_size_retired"

	for _, server := range servers {
		t.Run(server.name, func(t *testing.T) {
			session := open(t, dsnFor(server.env, server.dsn), driver.Options{}).(*pgConn)

			dropBoth := func() {
				for _, table := range []string{original, retired} {
					if _, err := session.conn.Exec(context.WithoutCancel(t.Context()), "DROP TABLE IF EXISTS "+quote(table)); err != nil {
						t.Errorf("dropping %s: %v", table, err)
					}
				}
			}

			dropBoth()
			t.Cleanup(dropBoth)

			exec(t, session, `CREATE TABLE migr_size_original (id bigint PRIMARY KEY, pad text)`)
			exec(t, session, `INSERT INTO migr_size_original SELECT g, repeat('x', 200) FROM generate_series(1, 5000) g`)

			before, found, err := session.TableSize(t.Context(), original)
			if err != nil || !found || before < 5000*200 {
				t.Fatalf("a table of 5000 rows of 200 bytes reads as %d bytes (found %v, %v)", before, found, err)
			}

			exec(t, session, `ALTER TABLE migr_size_original RENAME TO migr_size_retired`)

			after, found, err := session.TableSize(t.Context(), retired)
			if err != nil || !found || after != before {
				t.Errorf("renamed as a cutover retires it, the table reads as %d bytes (found %v, %v), want %d",
					after, found, err, before)
			}

			if _, found, err := session.TableSize(t.Context(), original); err != nil || found {
				t.Errorf("a name no table holds any more reads as found (%v)", err)
			}
		})
	}
}

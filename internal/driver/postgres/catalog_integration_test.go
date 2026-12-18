//go:build integration

package postgres

import (
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestASessionNamesTheDatabaseItIsConnectedTo(t *testing.T) {
	for at, server := range servers {
		t.Run(server.name, func(t *testing.T) {
			dsn := dsnFor(servers[at].env, servers[at].dsn)

			parsed, err := pgx.ParseConfig(dsn)
			if err != nil {
				t.Fatalf("parsing the test DSN: %v", err)
			}

			session := scratchSession(t, at)
			if got := session.Catalog(); got == "" || got != parsed.Database {
				t.Errorf("the session names its database %q, want %q: a replication slot's name is unique "+
					"across the whole server, so two databases a group migrates at once must name theirs apart",
					got, parsed.Database)
			}
		})
	}
}

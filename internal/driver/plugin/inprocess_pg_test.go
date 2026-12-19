//go:build integration

package plugin

import (
	"context"
	"testing"

	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/driver/postgres"
	conformance "github.com/tosunlab/migr/test/conformance/driver"
)

// pgDSN reaches the PostgreSQL 17 server test/docker-compose.yml brings up.
const pgDSN = "postgres://migr:migr@127.0.0.1:25417/migr?sslmode=disable"

func TestTheConformanceSuitePassesOverAPipeToPostgres(t *testing.T) {
	p := inProcess(t, postgres.New, driver.Options{})

	conn, err := p.Open(context.Background(), pgDSN)
	if err != nil {
		t.Fatalf("opening a PostgreSQL session through the proxy: %v", err)
	}

	t.Cleanup(func() { _ = conn.Close(context.Background()) })

	conformance.Suite{Driver: p, Conn: conn}.Run(t)

	t.Log("The proxy runs the driver conformance suite over an io.Pipe against a real PostgreSQL 17")
	t.Log("server, so a session carrying a live capability declaration, a catalog and payload-")
	t.Log("dependent verdicts crosses the protocol. The shadow and change-stream paths this opens")
	t.Log("are then exercised by the zerodowntime run against the same server.")
}

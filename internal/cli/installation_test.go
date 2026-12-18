package cli

import (
	"testing"

	"github.com/tosunlab/migr/internal/config"
	"github.com/tosunlab/migr/internal/engine"
)

// catalogedConn is a session that names the database it is connected to.
type catalogedConn struct {
	*fakeConn
	// catalog is the database it names.
	catalog string
}

// Catalog returns the database this session names.
func (c catalogedConn) Catalog() string { return c.catalog }

func TestTwoDatabasesSharingASchemaNameTheirChangeStreamsApart(t *testing.T) {
	cfg := &config.Config{History: config.History{Table: "migr_history"}}
	target := &target{cfg: cfg, db: config.Database{Schema: "public"}}

	acme := target.installation(catalogedConn{fakeConn: &fakeConn{fake: &fake{}}, catalog: "app_acme"})
	globex := target.installation(catalogedConn{fakeConn: &fakeConn{fake: &fake{}}, catalog: "app_globex"})

	if engine.CaptureName(acme, "orders", "20261101T090000") == engine.CaptureName(globex, "orders", "20261101T090000") {
		t.Errorf("app_acme and app_globex, both in schema public, name one change stream (%s): a "+
			"replication slot's name is unique across the whole server, so a group migrating both at once "+
			"would have the second fail to create it", acme)
	}

	if got := target.installation(&fakeConn{fake: &fake{}}); got != "public.migr_history" {
		t.Errorf("a session naming no database is installed as %q, want the schema and table alone", got)
	}
}

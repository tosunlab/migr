//go:build integration

package postgres

import (
	"context"
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

func TestAnExtensionReadsBackAtTheVersionItWasInstalled(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		dropExtensions(t, session, "pgcrypto", "hstore")
		t.Cleanup(func() { dropExtensions(t, session, "pgcrypto", "hstore") })

		apply(t, session, ir.Operations{
			ir.CreateExtension{Extension: "pgcrypto"},
			ir.CreateExtension{Extension: "hstore", ExtensionDef: ir.ExtensionDef{Version: ptr("1.4")}},
		})

		snapshot := introspect(t, session)

		crypto, held := snapshot.Extension("pgcrypto")
		if !held || crypto.Version == nil || *crypto.Version != "1.3" {
			t.Errorf("pgcrypto installed with no version read back as %+v (held=%v), want its "+
				"installed version \"1.3\" stated", crypto.ExtensionDef, held)
		}

		if !crypto.Equal(schema.Extension{Name: "pgcrypto"}) {
			t.Error("a stated installed version must agree with an absent one asked for, so a " +
				"defaulted install does not read back as drift")
		}

		store, held := snapshot.Extension("hstore")
		if !held || store.Version == nil || *store.Version != "1.4" {
			t.Errorf("hstore at 1.4 read back as %+v (held=%v), want version \"1.4\"", store.ExtensionDef, held)
		}
	})
}

func TestAnExtensionInstalledAtItsDefaultVersionRoundTripsThroughItsDerivedDown(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		if !extensionAvailable(t, session, "hstore") {
			t.Skip("hstore is not available on this server")
		}

		dropExtensions(t, session, "hstore")
		t.Cleanup(func() { dropExtensions(t, session, "hstore") })

		installed := defaultVersionOf(t, session, "hstore")
		create := ir.CreateExtension{Extension: "hstore", ExtensionDef: ir.ExtensionDef{Version: ptr(installed)}}

		apply(t, session, ir.Operations{create})
		built := describeSchema(t, session)

		read, _ := introspect(t, session).Extension("hstore")
		if read.Version == nil || *read.Version != installed {
			t.Errorf("hstore installed at its default version %q read back as %+v", installed, read.ExtensionDef)
		}

		apply(t, session, ir.Operations{reverse(t, create)})
		if _, held := introspect(t, session).Extension("hstore"); held {
			t.Fatal("the derived drop left hstore installed")
		}

		apply(t, session, ir.Operations{reverse(t, reverse(t, create))})
		if rebuilt := describeSchema(t, session); rebuilt != built {
			t.Errorf("installing at the default version then round-tripping its derived down diverged:\n"+
				"--- built\n%s--- rebuilt\n%s", built, rebuilt)
		}

		t.Log("With the version read as nil when it equalled the default, the derived down carried")
		t.Log("version \"1.8\" while the schema read back as none, so the gate refused the drop and")
		t.Log("diff --check reported drift on an untouched database. The version is read as installed.")
	})
}

func TestThePlacementGuardWorksInAMixedCaseSchema(t *testing.T) {
	const mixed = "Tenant.X"

	for _, server := range servers {
		t.Run(server.name, func(t *testing.T) {
			dsn := dsnFor(server.env, server.dsn)
			admin := openSession(t, dsn)

			if !extensionAvailable(t, admin, "hstore") {
				t.Skip("hstore is not available on this server")
			}

			exec(t, admin, `DROP EXTENSION IF EXISTS hstore`)
			exec(t, admin, `DROP SCHEMA IF EXISTS `+quote(mixed)+` CASCADE`)
			exec(t, admin, `CREATE SCHEMA `+quote(mixed))
			t.Cleanup(func() {
				if _, err := admin.conn.Exec(context.WithoutCancel(t.Context()),
					`DROP SCHEMA IF EXISTS `+quote(mixed)+` CASCADE`); err != nil {
					t.Errorf("dropping the mixed-case schema: %v", err)
				}
			})

			tenant := sessionIn(t, dsn, mixed)
			apply(t, tenant, ir.Operations{ir.CreateExtension{Extension: "hstore"}})

			if _, held := introspect(t, tenant).Extension("hstore"); !held {
				t.Error("hstore installed into a mixed-case schema did not read back")
			}

			t.Log("The guard compares schema names; casting current_schema() to regnamespace would")
			t.Log("have re-parsed \"Tenant.X\" and errored on a correctly placed extension.")
		})
	}
}

func TestEveryObjectAnExtensionOwnsIsLeftOutOfTheSnapshot(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		if !extensionAvailable(t, session, "pg_stat_statements") {
			t.Skip("pg_stat_statements is not available on this server")
		}

		dropExtensions(t, session, "pg_stat_statements")
		t.Cleanup(func() { dropExtensions(t, session, "pg_stat_statements") })

		apply(t, session, ir.Operations{ir.CreateExtension{Extension: "pg_stat_statements"}})

		snapshot := introspect(t, session)

		if _, held := snapshot.Extension("pg_stat_statements"); !held {
			t.Fatal("pg_stat_statements installed but was not read back as an extension")
		}

		for _, view := range snapshot.Views {
			if strings.HasPrefix(view.Name, "pg_stat_statements") {
				t.Errorf("the extension's view %q read back as a user view", view.Name)
			}
		}

		if len(snapshot.Tables) != 0 {
			t.Errorf("the extension left tables in the snapshot: %s", describeTables(snapshot))
		}

		t.Log("pg_stat_statements installs views into the current schema; without the pg_depend")
		t.Log("deptype 'e' exclusion they would read back as the operator's own views and a diff")
		t.Log("would propose dropping them.")
	})
}

func TestAPinnedExtensionFailsTheWholeMigration(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		const pinned = "adminpack"
		if !extensionAvailable(t, session, pinned) {
			t.Skipf("%s is not available here, so its placement is exercised by the guard test instead", pinned)
		}

		dropExtensions(t, session, pinned)
		t.Cleanup(func() { dropExtensions(t, session, pinned) })

		err := applyOps(t, session, ir.Operations{ir.CreateExtension{Extension: pinned}})
		if err == nil || !strings.Contains(err.Error(), "current schema") {
			t.Errorf("installing the pinned extension %q was not refused clearly: %v", pinned, err)
		}

		if _, held := introspect(t, session).Extension(pinned); held {
			t.Errorf("the pinned extension %q was left installed after its migration failed", pinned)
		}
	})
}

func TestThePlacementGuardRejectsAnExtensionOutsideTheTrackedSchema(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		dropExtensions(t, session, "hstore")
		exec(t, session, `DROP SCHEMA IF EXISTS migr_pinned_probe CASCADE`)
		exec(t, session, `CREATE SCHEMA migr_pinned_probe`)
		t.Cleanup(func() {
			dropExtensions(t, session, "hstore")
			if _, err := session.conn.Exec(context.WithoutCancel(t.Context()),
				`DROP SCHEMA IF EXISTS migr_pinned_probe CASCADE`); err != nil {
				t.Errorf("dropping the probe schema: %v", err)
			}
		})

		exec(t, session, `CREATE EXTENSION hstore SCHEMA migr_pinned_probe`)

		statements := sql(t, ir.CreateExtension{Extension: "hstore"})
		_, err := session.conn.Exec(t.Context(), statements[len(statements)-1])
		if err == nil || !strings.Contains(err.Error(), "current schema") {
			t.Errorf("the guard did not reject an extension installed outside the current schema: %v", err)
		}
	})
}

// dropExtensions removes each named extension across the database, which extensions are unique over rather than per schema.
func dropExtensions(t *testing.T, session *pgConn, names ...string) {
	t.Helper()

	for _, name := range names {
		if _, err := session.conn.Exec(context.WithoutCancel(t.Context()),
			`DROP EXTENSION IF EXISTS `+quote(name)+` CASCADE`); err != nil {
			t.Errorf("dropping extension %q: %v", name, err)
		}
	}
}

// defaultVersionOf returns the version a server installs an extension at when none is stated.
func defaultVersionOf(t *testing.T, session *pgConn, name string) string {
	t.Helper()

	var version string
	if err := session.conn.QueryRow(t.Context(),
		`SELECT default_version FROM pg_available_extensions WHERE name = $1`, name).Scan(&version); err != nil {
		t.Fatalf("reading the default version of %q: %v", name, err)
	}

	return version
}

// extensionAvailable reports whether this server offers an extension to install at all.
func extensionAvailable(t *testing.T, session *pgConn, name string) bool {
	t.Helper()

	var available bool
	if err := session.conn.QueryRow(t.Context(),
		`SELECT EXISTS(SELECT 1 FROM pg_available_extensions WHERE name = $1)`, name).Scan(&available); err != nil {
		t.Fatalf("checking whether %q is available: %v", name, err)
	}

	return available
}

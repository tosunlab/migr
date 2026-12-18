package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/cli"
)

// tenants are the three databases one templated entry expands into, the middle one made to fail.
var tenants = []string{"acme", "globex", "initech"}

// failingTenant is the tenant whose database file is a directory, which SQLite cannot open.
const failingTenant = "globex"

// tenantProject stages a project whose one database entry is a template over three SQLite files, one unopenable.
func tenantProject(t *testing.T) (config, dir string) {
	t.Helper()

	dir = t.TempDir()
	config = filepath.Join(dir, "migr.yaml")

	body := fmt.Sprintf(`version: 1
migrations:
  dir: ./migrations
  language: sql
databases:
  tenants:
    driver: sqlite
    dsn: %s
    tenants: [%s]
history:
  table: %s
lock:
  timeout: 5s
validation:
  allow_destructive: [raw]
`, filepath.Join(dir, "{tenant}.db"), strings.Join(tenants, ", "), sqliteHistoryTable)

	if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
		t.Fatalf("staging migr.yaml: %v", err)
	}

	if err := os.MkdirAll(filepath.Join(dir, "migrations"), 0o750); err != nil {
		t.Fatalf("staging the migrations directory: %v", err)
	}

	migration := "-- migr:up\nCREATE TABLE e2e_orders (id integer PRIMARY KEY);\n\n" +
		"-- migr:down\nDROP TABLE e2e_orders;\n"
	if err := os.WriteFile(filepath.Join(dir, "migrations", "20261101T090000_add_e2e_orders.sql"),
		[]byte(migration), 0o600); err != nil {
		t.Fatalf("staging the migration: %v", err)
	}

	if err := os.Mkdir(filepath.Join(dir, failingTenant+".db"), 0o750); err != nil {
		t.Fatalf("making %s's database unopenable: %v", failingTenant, err)
	}

	return config, dir
}

func TestAGroupMigratesEveryTenantAndReportsTheOneThatFailedWithoutHidingTheOthers(t *testing.T) {
	config, dir := tenantProject(t)

	out, err := migrReport(t, config, "up", "--database", "tenants", "--parallel", "3")
	if got := cli.ExitCode(err); got != cli.ExitRuntime {
		t.Fatalf("migr up over the group exited %d (%v), want %d: one tenant failed to connect",
			got, err, cli.ExitRuntime)
	}

	for _, tenant := range tenants {
		if !strings.Contains(out, "== tenants/"+tenant+"\n") {
			t.Errorf("the output has no section for tenants/%s:\n%s", tenant, out)
		}
	}

	if !strings.Contains(out, "3 databases: 2 succeeded, 1 failed") ||
		!strings.Contains(out, "tenants/globex   failed (exit 1)") {
		t.Errorf("the summary does not say which tenant failed:\n%s", out)
	}

	for _, tenant := range tenants {
		if tenant == failingTenant {
			continue
		}

		if applied := sqliteApplied(sqliteRecorded(t, filepath.Join(dir, tenant+".db")), "up"); applied != 1 {
			t.Errorf("tenants/%s recorded %d applied migrations, want 1: a failure elsewhere stopped it", tenant, applied)
		}
	}

	if !strings.Contains(err.Error(), "1 of 3 databases failed: tenants/globex (exit 1)") {
		t.Errorf("the failure does not name the tenant: %v", err)
	}
}

func TestAGroupReportsEveryTenantInOneJSONDocument(t *testing.T) {
	config, _ := tenantProject(t)

	out, err := migrReport(t, config, "--json", "status", "--database", "tenants")
	if got := cli.ExitCode(err); got != cli.ExitRuntime {
		t.Fatalf("migr status over the group exited %d (%v), want %d", got, err, cli.ExitRuntime)
	}

	var doc struct {
		Databases []struct {
			Database string          `json:"database"`
			Code     int             `json:"code"`
			Output   json.RawMessage `json:"output"`
			Error    *struct {
				Code int `json:"code"`
			} `json:"error"`
		} `json:"databases"`
		Succeeded int `json:"succeeded"`
		Failed    int `json:"failed"`
	}

	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("the output is not one JSON document: %v\n%s", err, out)
	}

	if doc.Succeeded != 2 || doc.Failed != 1 || len(doc.Databases) != len(tenants) {
		t.Fatalf("the document counts %d succeeded and %d failed over %d databases, want 2, 1 and 3:\n%s",
			doc.Succeeded, doc.Failed, len(doc.Databases), out)
	}

	for i, tenant := range tenants {
		got := doc.Databases[i]
		if got.Database != "tenants/"+tenant {
			t.Errorf("database %d is %q, want tenants/%s: a group reports in the order migr.yaml lists it",
				i, got.Database, tenant)
		}

		failed := tenant == failingTenant
		if failed != (got.Error != nil) || failed != (got.Code != 0) || failed == (len(got.Output) > 0) {
			t.Errorf("tenants/%s reported code %d, error %v and %d bytes of output", tenant, got.Code,
				got.Error != nil, len(got.Output))
		}
	}
}

func TestAGroupOfGoTenantsSharingOneRunnerMigratesEveryOne(t *testing.T) {
	config := keyedProject(t)
	dir := filepath.Dir(config)

	body, err := os.ReadFile(config)
	if err != nil {
		t.Fatalf("reading migr.yaml: %v", err)
	}

	templated := strings.Replace(string(body), "dsn: "+filepath.Join(dir, "app.db"),
		"dsn: "+filepath.Join(dir, "{tenant}.db")+"\n    tenants: ["+strings.Join(tenants, ", ")+"]", 1)
	if err := os.WriteFile(config, []byte(templated), 0o600); err != nil {
		t.Fatalf("templating migr.yaml: %v", err)
	}

	out := migrOut(t, config, "up", "--parallel", "3")

	if !strings.Contains(out, "3 databases: 3 succeeded, 0 failed") {
		t.Errorf("three tenants building one Go runner at once did not all succeed:\n%s", out)
	}

	for _, tenant := range tenants {
		conn := sqliteOpened(t, filepath.Join(dir, tenant+".db"), "migr_keyed_history")

		log, err := conn.History().List(t.Context())
		if err != nil {
			t.Fatalf("reading tenants/%s's history: %v", tenant, err)
		}

		if applied := sqliteApplied(log, "up"); applied != 2 {
			t.Errorf("tenants/%s recorded %d applied migrations, want 2", tenant, applied)
		}
	}
}

func TestOneTenantOfAGroupRunsAlone(t *testing.T) {
	config, dir := tenantProject(t)

	migrOut(t, config, "up", "--database", "tenants/acme")

	if applied := sqliteApplied(sqliteRecorded(t, filepath.Join(dir, "acme.db")), "up"); applied != 1 {
		t.Errorf("tenants/acme recorded %d applied migrations, want 1", applied)
	}

	if _, err := os.Stat(filepath.Join(dir, "initech.db")); !os.IsNotExist(err) {
		t.Errorf("naming one tenant touched another's database: %v", err)
	}
}

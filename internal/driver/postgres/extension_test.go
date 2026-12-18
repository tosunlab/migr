package postgres

import (
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/ir"
)

func TestCompileCreateExtensionStatesAVersionItIsGiven(t *testing.T) {
	statements := sql(t, ir.CreateExtension{Extension: "hstore",
		ExtensionDef: ir.ExtensionDef{Version: ptr("1.4")}})

	if len(statements) != 2 {
		t.Fatalf("create_extension compiled to %d statements: %v", len(statements), statements)
	}

	if statements[0] != `CREATE EXTENSION "hstore" VERSION '1.4';` {
		t.Errorf("the create statement is %q", statements[0])
	}
}

func TestCompileCreateExtensionAtTheDefaultVersionStatesNone(t *testing.T) {
	statements := sql(t, ir.CreateExtension{Extension: "pgcrypto"})

	if statements[0] != `CREATE EXTENSION "pgcrypto";` {
		t.Errorf("a create at the default version is %q, want no VERSION clause", statements[0])
	}
}

func TestCreateExtensionGuardsAgainstInstallingOutsideTheTrackedSchema(t *testing.T) {
	statements := sql(t, ir.CreateExtension{Extension: "pgcrypto"})

	if len(statements) != 2 {
		t.Fatalf("create_extension compiled to %d statements, want a create and a placement guard: %v",
			len(statements), statements)
	}

	guard := statements[1]
	for _, want := range []string{"current_schema()", "extnamespace", "RAISE EXCEPTION", "'pgcrypto'"} {
		if !strings.Contains(guard, want) {
			t.Errorf("the placement guard does not mention %s: %q", want, guard)
		}
	}

	t.Log("An extension pinned to another schema by its control file installs there whatever the")
	t.Log("create says, and migr reads only the current schema, so without this guard the migration")
	t.Log("would report success while installing the extension where migr cannot see it.")
}

func TestCompileDropExtensionRestrictsAndNeverCascades(t *testing.T) {
	statements := sql(t, ir.DropExtension{Extension: "hstore"})

	if len(statements) != 1 || statements[0] != `DROP EXTENSION "hstore" RESTRICT;` {
		t.Errorf("drop_extension compiled to %v, want a RESTRICT that never cascades", statements)
	}

	if strings.Contains(statements[0], "CASCADE") {
		t.Error("drop_extension must not cascade to whatever still depends on the extension")
	}
}

func TestAnOverlongExtensionNameIsRefused(t *testing.T) {
	refusalFor(t, ir.CreateExtension{Extension: strings.Repeat("a", maxIdentifier+1)})
}

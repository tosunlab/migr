//go:build integration

package mysql

import (
	"errors"
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/ir"
)

func TestAnIdentityTableRoundTripsThroughIntrospectionAndItsReverse(t *testing.T) {
	eachServer(t, func(t *testing.T, s server, c *mysqlConn) {
		table := owned(t, "tickets")
		dropLater(t, c, table)
		drop(t.Context(), c, table)

		create := ir.CreateTable{Table: table, Columns: []ir.Column{
			{Name: "id", Type: liveType(t, "int64"), Identity: ir.IdentityByDefault},
			{Name: "title", Type: liveType(t, "string(255)")},
		}, PrimaryKey: []string{"id"}}

		applyOps(t, c, ir.Operations{create})

		id := columnIn(t, tableIn(t, introspect(t, c), table), "id")
		if id.Identity != ir.IdentityByDefault {
			t.Errorf("the identity column read back as %q, want %q", id.Identity, ir.IdentityByDefault)
		}

		if id.Beyond != nil {
			t.Errorf("the identity column is marked beyond %q, so a differ would act on it", id.Beyond.Detail)
		}

		exec(t, c, "INSERT INTO "+quote(table)+" (title) VALUES ('first'), ('second')")

		if got := scalar(t, c, "SELECT count(*) FROM "+quote(table)+" WHERE id > 0"); got != "2" {
			t.Errorf("the engine numbered %s of the two inserts, want both", got)
		}

		applyOps(t, c, ir.Operations{reverse(t, create)})

		if _, held := introspect(t, c).Table(table); held {
			t.Errorf("the reversed create left the table behind, so the schema did not return to its start")
		}

		t.Log("A BY DEFAULT identity reads back exactly, numbers an insert that gives no value, and its")
		t.Log("derived inverse drops the table: create -> introspect -> reverse returns to the start.")
	})
}

func TestASelfNumberingColumnKeepsItsCounterAcrossAnIntegerTypeChange(t *testing.T) {
	eachServer(t, func(t *testing.T, s server, c *mysqlConn) {
		table := owned(t, "grows")
		dropLater(t, c, table)
		drop(t.Context(), c, table)

		applyOps(t, c, ir.Operations{ir.CreateTable{Table: table, Columns: []ir.Column{
			{Name: "id", Type: liveType(t, "int32"), Identity: ir.IdentityByDefault},
		}, PrimaryKey: []string{"id"}}})

		exec(t, c, "INSERT INTO "+quote(table)+" () VALUES (), (), ()")
		exec(t, c, "DELETE FROM "+quote(table)+" WHERE id = 3")

		before := counterOf(t, c, table)

		applyOps(t, c, ir.Operations{ir.AlterColumn{Table: table, Column: "id",
			Type: typePointerLive(t, "int64")}})

		if after := counterOf(t, c, table); after != before {
			t.Errorf("the counter moved from %s to %s across the type change", before, after)
		}

		id := columnIn(t, tableIn(t, introspect(t, c), table), "id")
		if id.Identity != ir.IdentityByDefault {
			t.Errorf("the column stopped numbering itself after the type change: %+v", id)
		}

		exec(t, c, "INSERT INTO "+quote(table)+" () VALUES ()")

		if got := scalar(t, c, "SELECT max(id) FROM "+quote(table)); got != before {
			t.Errorf("the next value was %s, want the kept counter %s", got, before)
		}

		t.Log("int -> bigint is a COPY on both servers (measured: not INPLACE, not INSTANT), and the")
		t.Log("redefinition restates AUTO_INCREMENT so the table's counter survives the rewrite.")
	})
}

func TestDroppingAPrimaryKeyThatLeadsASelfNumberingColumnFailsWithoutChangingTheTable(t *testing.T) {
	eachServer(t, func(t *testing.T, s server, c *mysqlConn) {
		leads := owned(t, "leads")
		shared := owned(t, "shared")
		plain := owned(t, "plain")
		dropLater(t, c, leads, shared, plain)
		drop(t.Context(), c, leads, shared, plain)

		applyOps(t, c, ir.Operations{ir.CreateTable{Table: leads, Columns: []ir.Column{
			{Name: "id", Type: liveType(t, "int64"), Identity: ir.IdentityByDefault},
		}, PrimaryKey: []string{"id"}}})

		stmts, err := compile(ir.DropPrimaryKey{Table: leads})
		if err != nil {
			t.Fatalf("compiling drop_primary_key: %v", err)
		}

		err = c.Exec(t.Context(), stmts[0])
		if err == nil {
			t.Fatalf("dropping the key over the only index leading the counter was accepted")
		}

		var keyErr *IndexKeyError
		if !errors.As(err, &keyErr) || !strings.Contains(err.Error(), "AUTO_INCREMENT") {
			t.Errorf("the server's 1075 did not surface as a failure naming the self-numbering column: %v", err)
		}

		if pk := scalar(t, c, "SELECT count(*) FROM information_schema.TABLE_CONSTRAINTS "+
			"WHERE CONSTRAINT_SCHEMA = DATABASE() AND TABLE_NAME = ? AND CONSTRAINT_TYPE = 'PRIMARY KEY'",
			storedName(leads, c.folding)); pk != "1" {
			t.Errorf("the failed drop changed the table: it now has %s primary keys, want 1", pk)
		}

		exec(t, c, "CREATE TABLE "+quote(shared)+" (id bigint NOT NULL AUTO_INCREMENT, PRIMARY KEY (id), KEY k (id))")
		apply(t, c, ir.DropPrimaryKey{Table: shared})

		applyOps(t, c, ir.Operations{ir.CreateTable{Table: plain, Columns: []ir.Column{
			{Name: "code", Type: liveType(t, "string(16)")},
		}, PrimaryKey: []string{"code"}}})
		apply(t, c, ir.DropPrimaryKey{Table: plain})

		t.Log("drop_primary_key runs directly. The server's 1075 surfaces with the self-numbering column")
		t.Log("named and the table untouched, while a key the counter does not depend on -- another index")
		t.Log("still leading it, or no counter at all -- is dropped as before.")
	})
}

func TestADataCopyLeavesTheTargetCounterPastEveryIdItWrote(t *testing.T) {
	eachServer(t, func(t *testing.T, s server, c *mysqlConn) {
		source := owned(t, "src")
		target := owned(t, "dst")
		dropLater(t, c, source, target)
		drop(t.Context(), c, source, target)

		for _, table := range []string{source, target} {
			applyOps(t, c, ir.Operations{ir.CreateTable{Table: table, Columns: []ir.Column{
				{Name: "id", Type: liveType(t, "int64"), Identity: ir.IdentityByDefault},
				{Name: "title", Type: liveType(t, "string(255)")},
			}, PrimaryKey: []string{"id"}}})
		}

		exec(t, c, "INSERT INTO "+quote(source)+" (title) VALUES ('a'), ('b'), ('c'), ('d'), ('e')")

		apply(t, c, ir.DataCopy{From: source, To: target, Columns: []ir.CopyColumn{
			{From: "id", To: "id"}, {From: "title", To: "title"},
		}})

		if got := scalar(t, c, "SELECT count(*) FROM "+quote(target)); got != "5" {
			t.Fatalf("the data_copy wrote %s rows into the target, want 5", got)
		}

		exec(t, c, "INSERT INTO "+quote(target)+" (title) VALUES ('fresh')")

		if got := scalar(t, c, "SELECT id FROM "+quote(target)+" WHERE title = 'fresh'"); got != "6" {
			t.Errorf("after a data_copy of ids 1..5, the value-less insert got id %s, want 6", got)
		}

		t.Log("A real ir.DataCopy writes each row's own id into the target, and InnoDB advances the")
		t.Log("target's counter past the highest it saw, so the next value-less insert never collides.")
	})
}

func TestAFloatAutoIncrementColumnIsMarkedRatherThanReadAsAnIdentity(t *testing.T) {
	eachServer(t, func(t *testing.T, s server, c *mysqlConn) {
		table := owned(t, "fauto")
		dropLater(t, c, table)
		drop(t.Context(), c, table)

		exec(t, c, "CREATE TABLE "+quote(table)+" (id float NOT NULL AUTO_INCREMENT PRIMARY KEY)")

		id := columnIn(t, tableIn(t, introspect(t, c), table), "id")

		if id.Identity != "" {
			t.Errorf("a float AUTO_INCREMENT column read back as identity %q, which the IR refuses", id.Identity)
		}

		if id.Beyond == nil || !strings.Contains(id.Beyond.Detail, "AUTO_INCREMENT") {
			t.Errorf("a float AUTO_INCREMENT column is not marked unrepresentable: %+v", id.Beyond)
		}

		t.Log("MySQL numbers a float column too, but no identity the IR carries does, so it is marked")
		t.Log("instead of read as an identity the differ would propose and the IR would then refuse.")
	})
}

// counterOf reads a table's next AUTO_INCREMENT value out of SHOW CREATE TABLE, which is accurate where information_schema's cached stats are not.
func counterOf(t *testing.T, c *mysqlConn, table string) string {
	t.Helper()

	var name, created string
	if err := c.runner().QueryRowContext(t.Context(), "SHOW CREATE TABLE "+quote(table)).
		Scan(&name, &created); err != nil {
		t.Fatalf("reading the counter of %s: %v", table, err)
	}

	match := autoIncrementOption.FindStringSubmatch(created)
	if match == nil {
		t.Fatalf("the table carries no AUTO_INCREMENT counter:\n%s", created)
	}

	return match[1]
}

func TestAShadowOfAMigrCreatedIdentityTableKeepsNumberingAfterCutover(t *testing.T) {
	eachServer(t, func(t *testing.T, s server, c *mysqlConn) {
		table := owned(t, "orig")
		shadow := owned(t, "shadow")
		dropLater(t, c, table, shadow)
		drop(t.Context(), c, table, shadow)

		create := ir.CreateTable{Table: table, Columns: []ir.Column{
			{Name: "id", Type: liveType(t, "int64"), Identity: ir.IdentityByDefault},
			{Name: "label", Type: liveType(t, "string(40)")},
		}, PrimaryKey: []string{"id"}}
		applyOps(t, c, ir.Operations{create})

		exec(t, c, "INSERT INTO "+quote(table)+" (label) VALUES ('a'), ('b'), ('c')")
		exec(t, c, "DELETE FROM "+quote(table)+" WHERE id = 3")

		shadowCreate := create
		shadowCreate.Table = shadow
		applyOps(t, c, ir.Operations{shadowCreate})

		if err := c.carryAutoIncrement(t.Context(), driver.Shadow{Table: table, Shadow: shadow}); err != nil {
			t.Fatalf("carrying the counter to the shadow: %v", err)
		}

		want := counterOf(t, c, table)
		if got := counterOf(t, c, shadow); got != want {
			t.Errorf("the shadow's counter is %s and the table's is %s, so an id would be handed out "+
				"twice after cutover", got, want)
		}

		exec(t, c, "INSERT INTO "+quote(shadow)+" (id, label) SELECT id, label FROM "+quote(table))
		exec(t, c, "INSERT INTO "+quote(shadow)+" (label) VALUES ('fresh')")

		if got := scalar(t, c, "SELECT max(id) FROM "+quote(shadow)); got != want {
			t.Errorf("the shadow handed out id %s, want the carried counter %s past every copied id",
				got, want)
		}

		t.Log("The identity table and its shadow are both migr-created with AUTO_INCREMENT, and")
		t.Log("carryAutoIncrement copies the counter to the shadow before cutover, so a fresh insert")
		t.Log("afterwards never collides with a copied id: measured on both servers.")
	})
}

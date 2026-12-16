//go:build integration

package mysql

import (
	"testing"

	"github.com/tosunlab/migr/internal/ir"
)

// expandSetComment compiles a column set_comment against the database and runs what it became.
func expandSetComment(t *testing.T, c *mysqlConn, op ir.SetComment) {
	t.Helper()

	stmts, err := c.Expand(t.Context(), op)
	if err != nil {
		t.Fatalf("expanding set_comment on %s.%s: %v", op.Table, op.Column, err)
	}

	for _, stmt := range stmts {
		if err := c.Exec(t.Context(), stmt); err != nil {
			t.Fatalf("the expansion produced a statement the server refused:\n%s\n%v", stmt.SQL, err)
		}
	}
}

func TestSetCommentSetsAndRemovesATableAndColumnComment(t *testing.T) {
	eachServer(t, func(t *testing.T, s server, c *mysqlConn) {
		table := uniqueName(t) + "_c"

		dropLater(t, c, table)
		drop(t.Context(), c, table)

		apply(t, c, ir.CreateTable{Table: table, Columns: []ir.Column{
			{Name: "id", Type: liveType(t, "uuid")},
			{Name: "email", Type: liveType(t, "string(255)")},
		}, PrimaryKey: []string{"id"}})

		apply(t, c, ir.SetComment{Table: table, Comment: literal("everyone who can sign in")})
		expandSetComment(t, c, ir.SetComment{Table: table, Column: "email",
			Comment: literal("where receipts go, o'clock")})

		set := tableIn(t, introspect(t, c), table)
		if set.Comment != "everyone who can sign in" {
			t.Errorf("the table comment is %q after setting it", set.Comment)
		}

		if got := columnIn(t, set, "email").Comment; got != "where receipts go, o'clock" {
			t.Errorf("the column comment is %q after setting it", got)
		}

		apply(t, c, ir.SetComment{Table: table})
		expandSetComment(t, c, ir.SetComment{Table: table, Column: "email"})

		cleared := tableIn(t, introspect(t, c), table)
		if cleared.Comment != "" {
			t.Errorf("the table comment is %q after removing it", cleared.Comment)
		}

		if got := columnIn(t, cleared, "email").Comment; got != "" {
			t.Errorf("the column comment is %q after removing it", got)
		}
	})
}

func TestADerivedReverseRestoresTheCommentItReplaced(t *testing.T) {
	eachServer(t, func(t *testing.T, s server, c *mysqlConn) {
		table := uniqueName(t) + "_rc"

		dropLater(t, c, table)
		drop(t.Context(), c, table)

		apply(t, c, ir.CreateTable{Table: table, Columns: []ir.Column{
			{Name: "id", Type: liveType(t, "uuid")},
		}, PrimaryKey: []string{"id"}})

		apply(t, c, ir.SetComment{Table: table, Comment: literal("the first comment")})

		forward := ir.SetComment{Table: table, Comment: literal("the second comment"),
			From: &ir.CommentDef{Comment: literal("the first comment")}}
		apply(t, c, forward)

		back, err := forward.Reverse()
		if err != nil {
			t.Fatalf("reversing the set_comment: %v", err)
		}

		apply(t, c, back.(ir.SetComment))

		if got := tableIn(t, introspect(t, c), table).Comment; got != "the first comment" {
			t.Errorf("the reverse left the comment %q, and it replaced it with the one before", got)
		}
	})
}

func TestARetypePreservesAColumnsExistingComment(t *testing.T) {
	eachServer(t, func(t *testing.T, s server, c *mysqlConn) {
		table := uniqueName(t) + "_pc"

		dropLater(t, c, table)
		drop(t.Context(), c, table)

		apply(t, c, ir.CreateTable{Table: table, Columns: []ir.Column{
			{Name: "email", Type: liveType(t, "string(255)")},
		}})

		expandSetComment(t, c, ir.SetComment{Table: table, Column: "email",
			Comment: literal("the login")})

		expandAndRun(t, c, ir.AlterColumn{Table: table, Column: "email",
			Type: typePointerLive(t, "string(512)")})

		if got := columnIn(t, tableIn(t, introspect(t, c), table), "email").Comment; got != "the login" {
			t.Errorf("the retype left the comment %q, and a MODIFY that omits COMMENT drops it", got)
		}
	})
}

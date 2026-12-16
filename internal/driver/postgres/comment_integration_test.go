//go:build integration

package postgres

import (
	"testing"

	"github.com/tosunlab/migr/internal/ir"
)

func TestACommentIsSetOnATableAndAColumnAndReadBack(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		apply(t, session, ir.Operations{
			ir.CreateTable{Table: "users", Columns: []ir.Column{
				{Name: "email", Type: probeType(t, "string(255)"), Nullable: true},
			}},
			ir.SetComment{Table: "users", Comment: literal("everyone who can sign in"),
				From: &ir.CommentDef{}},
			ir.SetComment{Table: "users", Column: "email",
				Comment: literal("where receipts go, o'clock"), From: &ir.CommentDef{}},
		})

		table := tableIn(t, introspect(t, session), "users")

		if table.Comment != "everyone who can sign in" {
			t.Errorf("table comment reads back %q, want %q", table.Comment,
				"everyone who can sign in")
		}

		if got := columnIn(t, table, "email").Comment; got != "where receipts go, o'clock" {
			t.Errorf("column comment reads back %q, want %q", got, "where receipts go, o'clock")
		}
	})
}

func TestADerivedReverseRemovesACommentItDidNotReplace(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		set := ir.SetComment{Table: "users", Column: "email",
			Comment: literal("where receipts go"), From: &ir.CommentDef{}}

		apply(t, session, ir.Operations{
			ir.CreateTable{Table: "users", Columns: []ir.Column{
				{Name: "email", Type: probeType(t, "string(255)"), Nullable: true},
			}},
			set,
		})

		if got := columnIn(t, tableIn(t, introspect(t, session), "users"), "email").Comment; got != "where receipts go" {
			t.Fatalf("column comment reads back %q before the reverse", got)
		}

		apply(t, session, ir.Operations{reverse(t, set)})

		if got := columnIn(t, tableIn(t, introspect(t, session), "users"), "email").Comment; got != "" {
			t.Errorf("after the derived reverse the column still carries the comment %q", got)
		}
	})
}

func TestADerivedReverseRestoresTheCommentItReplaced(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		set := ir.SetComment{Table: "users", Comment: literal("the new description"),
			From: &ir.CommentDef{Comment: literal("the old description")}}

		apply(t, session, ir.Operations{
			ir.CreateTable{Table: "users", Columns: []ir.Column{
				{Name: "email", Type: probeType(t, "string(255)"), Nullable: true},
			}},
			ir.SetComment{Table: "users", Comment: literal("the old description"),
				From: &ir.CommentDef{}},
			set,
		})

		if got := tableIn(t, introspect(t, session), "users").Comment; got != "the new description" {
			t.Fatalf("table comment reads back %q before the reverse", got)
		}

		apply(t, session, ir.Operations{reverse(t, set)})

		if got := tableIn(t, introspect(t, session), "users").Comment; got != "the old description" {
			t.Errorf("after the derived reverse the table comment is %q, want it restored to %q",
				got, "the old description")
		}
	})
}

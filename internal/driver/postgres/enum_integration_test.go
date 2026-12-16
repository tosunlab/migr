//go:build integration

package postgres

import (
	"errors"
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

// applyEnum runs operations the way the executor does, expanding each deferred one against the session.
func applyEnum(t *testing.T, session *pgConn, ops ir.Operations) {
	t.Helper()

	for _, op := range ops {
		stmts, err := compile(op)
		if errors.Is(err, driver.ErrNeedsSession) {
			stmts, err = session.Expand(t.Context(), op)
		}

		if err != nil {
			t.Fatalf("%s: %v", op.Kind(), err)
		}

		for _, stmt := range stmts {
			if err := session.Exec(t.Context(), stmt); err != nil {
				t.Fatalf("%s: %v", op.Kind(), err)
			}
		}
	}
}

// enumType returns an enum logical type over the given labels, failing the test when they are illegal.
func enumType(t *testing.T, labels ...string) schema.Type {
	t.Helper()

	typed, err := schema.Enum(labels...)
	if err != nil {
		t.Fatalf("enum(%v): %v", labels, err)
	}

	return typed
}

func TestAnEnumColumnReadsBackExactlyAndRoundTrips(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		status := ir.Column{Name: "status", Type: enumType(t, "draft", "live"), Nullable: true,
			Comment: new("the post's state")}

		applyEnum(t, session, ir.Operations{
			ir.CreateTable{Table: "posts", Columns: []ir.Column{
				{Name: "id", Type: probeType(t, "int64")},
			}},
			ir.AddColumn{Table: "posts", Column: status},
		})

		if got := columnIn(t, tableIn(t, introspect(t, session), "posts"), "status").Comment; got != "the post's state" {
			t.Errorf("add_column on an enum dropped the column comment: %q", got)
		}

		built := describeSchema(t, session)
		column := columnIn(t, tableIn(t, introspect(t, session), "posts"), "status")

		if logical, _ := column.Type.Logical(); logical.String() != "enum(draft,live)" || !column.Type.Exact() {
			t.Fatalf("the enum column reads back as %s (%s)", column.Type, column.Type.Certainty())
		}

		if column.Beyond != nil {
			t.Errorf("an enum column is marked beyond: %s", column.Beyond.Detail)
		}

		if live, _ := session.liveColumnOf(t.Context(), "posts", "status"); !live.owned {
			t.Errorf("the enum type migr created is not marked owned")
		}

		drop := ir.DropColumn{Table: "posts", Column: "status", From: &status}
		applyEnum(t, session, ir.Operations{drop})

		if _, held := tableIn(t, introspect(t, session), "posts").Column("status"); held {
			t.Fatal("dropping the enum column left it behind")
		}

		applyEnum(t, session, ir.Operations{reverse(t, drop)})

		if rebuilt := describeSchema(t, session); rebuilt != built {
			t.Errorf("re-adding the enum column from its recorded from did not reach the same schema:\n"+
				"--- built\n%s--- rebuilt\n%s", built, rebuilt)
		}
	})
}

func TestAppendingLabelsAltersTheOwnedTypeInPlace(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		applyEnum(t, session, ir.Operations{
			ir.CreateTable{Table: "posts", Columns: []ir.Column{
				{Name: "status", Type: enumType(t, "draft", "live"), Nullable: true},
			}},
		})

		before, _ := session.liveColumnOf(t.Context(), "posts", "status")

		applyEnum(t, session, ir.Operations{ir.AlterColumn{Table: "posts", Column: "status",
			Type: probePointer(enumType(t, "draft", "review", "live")),
			From: &ir.ColumnState{Type: probePointer(enumType(t, "draft", "live"))}}})

		after, _ := session.liveColumnOf(t.Context(), "posts", "status")

		if after.typeName != before.typeName {
			t.Errorf("an append rebuilt the type (%q -> %q) rather than adding to it",
				before.typeName, after.typeName)
		}

		column := columnIn(t, tableIn(t, introspect(t, session), "posts"), "status")
		if logical, _ := column.Type.Logical(); logical.String() != "enum(draft,review,live)" {
			t.Errorf("the appended enum reads back as %s", column.Type)
		}
	})
}

func TestRemovingLabelsRebuildsToAFreshOwnedType(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		applyEnum(t, session, ir.Operations{
			ir.CreateTable{Table: "posts", Columns: []ir.Column{
				{Name: "status", Type: enumType(t, "draft", "review", "live"), Nullable: true},
			}},
		})

		before, _ := session.liveColumnOf(t.Context(), "posts", "status")

		applyEnum(t, session, ir.Operations{ir.AlterColumn{Table: "posts", Column: "status",
			Type: probePointer(enumType(t, "draft", "live")),
			From: &ir.ColumnState{Type: probePointer(enumType(t, "draft", "review", "live"))}}})

		after, _ := session.liveColumnOf(t.Context(), "posts", "status")

		if after.typeName == before.typeName {
			t.Errorf("a label removal kept the type %q rather than rebuilding it", before.typeName)
		}

		if exists, _ := session.typeExists(t.Context(), before.typeName); exists {
			t.Errorf("the old owned type %q was left behind after the rebuild", before.typeName)
		}

		column := columnIn(t, tableIn(t, introspect(t, session), "posts"), "status")
		if logical, _ := column.Type.Logical(); logical.String() != "enum(draft,live)" {
			t.Errorf("the rebuilt enum reads back as %s", column.Type)
		}
	})
}

func TestADefaultedEnumColumnKeepsItsDefaultAcrossARebuild(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		applyEnum(t, session, ir.Operations{
			ir.CreateTable{Table: "posts", Columns: []ir.Column{
				{Name: "status", Type: enumType(t, "draft", "review", "live"), Nullable: true,
					Default: ir.Literal("draft")},
			}},
		})

		applyEnum(t, session, ir.Operations{ir.AlterColumn{Table: "posts", Column: "status",
			Type: probePointer(enumType(t, "draft", "live")),
			From: &ir.ColumnState{Type: probePointer(enumType(t, "draft", "review", "live")),
				Default: ir.Literal("draft")}}})

		column := columnIn(t, tableIn(t, introspect(t, session), "posts"), "status")
		if column.Default == nil || column.Default.Literal == nil || *column.Default.Literal != "draft" {
			t.Errorf("the default did not survive the rebuild: %+v", column.Default)
		}
	})
}

func TestAnIndexOnAnEnumColumnDoesNotForceARebuildOrOrphanTheType(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		status := ir.Column{Name: "status", Type: enumType(t, "draft", "live"), Nullable: true}
		applyEnum(t, session, ir.Operations{
			ir.CreateTable{Table: "posts", Columns: []ir.Column{status}},
		})
		exec(t, session, `CREATE INDEX "idx_posts_status" ON "posts" ("status")`)

		before, _ := session.liveColumnOf(t.Context(), "posts", "status")

		applyEnum(t, session, ir.Operations{ir.AlterColumn{Table: "posts", Column: "status",
			Type: probePointer(enumType(t, "draft", "review", "live")),
			From: &ir.ColumnState{Type: probePointer(enumType(t, "draft", "live"))}}})

		after, _ := session.liveColumnOf(t.Context(), "posts", "status")
		if after.typeName != before.typeName {
			t.Errorf("an index on the column made the append rebuild (%q -> %q)",
				before.typeName, after.typeName)
		}

		applyEnum(t, session, ir.Operations{ir.DropColumn{Table: "posts", Column: "status",
			From: &status}})

		if exists, _ := session.typeExists(t.Context(), before.typeName); exists {
			t.Errorf("dropping the indexed enum column orphaned its type %q", before.typeName)
		}
	})
}

func TestAnAppendAppliesNullabilityAndDefaultBesideIt(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		applyEnum(t, session, ir.Operations{
			ir.CreateTable{Table: "posts", Columns: []ir.Column{
				{Name: "status", Type: enumType(t, "draft", "live"), Nullable: true},
			}},
		})
		exec(t, session, `INSERT INTO "posts" VALUES ('live')`)

		notNull := false
		applyEnum(t, session, ir.Operations{ir.AlterColumn{Table: "posts", Column: "status",
			Type: probePointer(enumType(t, "draft", "review", "live")), Nullable: &notNull,
			Default: ir.Literal("draft"),
			From:    &ir.ColumnState{Type: probePointer(enumType(t, "draft", "live"))}}})

		column := columnIn(t, tableIn(t, introspect(t, session), "posts"), "status")
		if column.Nullable {
			t.Error("the append did not apply SET NOT NULL beside it")
		}

		if column.Default == nil || column.Default.Literal == nil || *column.Default.Literal != "draft" {
			t.Errorf("the append did not apply the default beside it: %+v", column.Default)
		}
	})
}

func TestAnAlterWithNoLabelChangeDoesNotRewrite(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		applyEnum(t, session, ir.Operations{
			ir.CreateTable{Table: "posts", Columns: []ir.Column{
				{Name: "status", Type: enumType(t, "draft", "live"), Nullable: true},
			}},
		})

		before, _ := session.liveColumnOf(t.Context(), "posts", "status")

		notNull := false
		applyEnum(t, session, ir.Operations{ir.AlterColumn{Table: "posts", Column: "status",
			Type: probePointer(enumType(t, "draft", "live")), Nullable: &notNull,
			From: &ir.ColumnState{Type: probePointer(enumType(t, "draft", "live"))}}})

		after, _ := session.liveColumnOf(t.Context(), "posts", "status")
		if after.typeName != before.typeName {
			t.Errorf("a nullability-only alter rebuilt the type (%q -> %q)", before.typeName, after.typeName)
		}

		if columnIn(t, tableIn(t, introspect(t, session), "posts"), "status").Nullable {
			t.Error("the nullability change was not applied")
		}
	})
}

func TestAShadowRefusesAnEnumOperation(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		err := session.Shadows(ir.AddColumn{Table: "posts", Column: ir.Column{
			Name: "status", Type: enumType(t, "draft", "live"), Nullable: true}})

		if err == nil || !strings.Contains(err.Error(), "enum") {
			t.Errorf("a shadow accepted an enum add_column: %v", err)
		}
	})
}

func TestARebuildIsRefusedWhenACheckOrPartialIndexNamesALabel(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		applyEnum(t, session, ir.Operations{
			ir.CreateTable{Table: "posts", Columns: []ir.Column{
				{Name: "status", Type: enumType(t, "draft", "review", "live"), Nullable: true},
			}},
		})
		exec(t, session, `CREATE INDEX "idx_live" ON "posts" ("status") WHERE "status" = 'live'`)

		_, err := session.Expand(t.Context(), ir.AlterColumn{Table: "posts", Column: "status",
			Type: probePointer(enumType(t, "draft", "live")),
			From: &ir.ColumnState{Type: probePointer(enumType(t, "draft", "review", "live"))}})

		if err == nil || !strings.Contains(err.Error(), "idx_live") {
			t.Errorf("a rebuild behind a partial index naming a label was not refused naming it: %v", err)
		}
	})
}

func TestAnEnumColumnChangesToANonStringTypeThroughTheRightCast(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		applyEnum(t, session, ir.Operations{
			ir.CreateTable{Table: "posts", Columns: []ir.Column{
				{Name: "level", Type: enumType(t, "1", "2", "3"), Nullable: true},
			}},
		})
		exec(t, session, `INSERT INTO "posts" VALUES ('2')`)

		applyEnum(t, session, ir.Operations{ir.AlterColumn{Table: "posts", Column: "level",
			Type: probePointer(probeType(t, "int32")),
			From: &ir.ColumnState{Type: probePointer(enumType(t, "1", "2", "3"))}}})

		column := columnIn(t, tableIn(t, introspect(t, session), "posts"), "level")
		if logical, _ := column.Type.Logical(); logical.String() != "int32" {
			t.Errorf("enum->int32 read back as %s", column.Type)
		}
	})
}

func TestAMaterializedViewDoesNotForceAnEnumRebuild(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		applyEnum(t, session, ir.Operations{
			ir.CreateTable{Table: "posts", Columns: []ir.Column{
				{Name: "status", Type: enumType(t, "draft", "live"), Nullable: true},
			}},
		})
		exec(t, session, `CREATE MATERIALIZED VIEW "mv" AS SELECT "status" FROM "posts"`)

		before, _ := session.liveColumnOf(t.Context(), "posts", "status")

		applyEnum(t, session, ir.Operations{ir.AlterColumn{Table: "posts", Column: "status",
			Type: probePointer(enumType(t, "draft", "review", "live")),
			From: &ir.ColumnState{Type: probePointer(enumType(t, "draft", "live"))}}})

		after, _ := session.liveColumnOf(t.Context(), "posts", "status")
		if after.typeName != before.typeName {
			t.Errorf("a materialized view made the append rebuild (%q -> %q)",
				before.typeName, after.typeName)
		}
	})
}

func TestABareLiteralDefaultIsQuotedWhenRestoredOntoAnEnum(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		exec(t, session, `CREATE TABLE "posts" ("level" integer DEFAULT 1)`)

		applyEnum(t, session, ir.Operations{ir.AlterColumn{Table: "posts", Column: "level",
			Type: probePointer(enumType(t, "1", "2", "3")),
			From: &ir.ColumnState{Type: probePointer(probeType(t, "int32"))}}})

		column := columnIn(t, tableIn(t, introspect(t, session), "posts"), "level")
		if column.Default == nil || column.Default.Literal == nil || *column.Default.Literal != "1" {
			t.Errorf("a bare-literal default was not quoted onto the enum: %+v", column.Default)
		}
	})
}

func TestARebuildIsRefusedBehindAnExpressionIndexNamingALabel(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		applyEnum(t, session, ir.Operations{
			ir.CreateTable{Table: "posts", Columns: []ir.Column{
				{Name: "status", Type: enumType(t, "draft", "live", "gone"), Nullable: true},
			}},
		})
		exec(t, session, `CREATE INDEX "idx_expr" ON "posts" (("status" = 'live'))`)

		_, err := session.Expand(t.Context(), ir.AlterColumn{Table: "posts", Column: "status",
			Type: probePointer(enumType(t, "draft", "live")),
			From: &ir.ColumnState{Type: probePointer(enumType(t, "draft", "live", "gone"))}})

		if err == nil || !strings.Contains(err.Error(), "idx_expr") {
			t.Errorf("a rebuild behind an expression index naming a label was not refused naming it: %v", err)
		}
	})
}

func TestANoOpEnumAlterIsRefused(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		applyEnum(t, session, ir.Operations{
			ir.CreateTable{Table: "posts", Columns: []ir.Column{
				{Name: "status", Type: enumType(t, "draft", "live"), Nullable: true},
			}},
		})

		_, err := session.Expand(t.Context(), ir.AlterColumn{Table: "posts", Column: "status",
			Type: probePointer(enumType(t, "draft", "live")),
			From: &ir.ColumnState{Type: probePointer(enumType(t, "draft", "live"))}})

		if err == nil || !strings.Contains(err.Error(), "changes nothing") {
			t.Errorf("an enum alter that changes nothing was not refused: %v", err)
		}
	})
}

func TestDropRetiredFreesAnOrphanedOwnedEnumTypeButKeepsAUsedOne(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		exec(t, session, `CREATE TYPE "orphan" AS ENUM ('a', 'b')`)
		exec(t, session, `COMMENT ON TYPE "orphan" IS 'migr: owned enum'`)

		applyEnum(t, session, ir.Operations{
			ir.CreateTable{Table: "posts", Columns: []ir.Column{
				{Name: "status", Type: enumType(t, "draft", "live"), Nullable: true},
			}},
		})
		used, _ := session.liveColumnOf(t.Context(), "posts", "status")

		stmts, err := session.DropRetired(driver.Shadow{Retired: "no_such_table"})
		if err != nil {
			t.Fatalf("DropRetired: %v", err)
		}

		for _, stmt := range stmts {
			if err := session.Exec(t.Context(), stmt); err != nil {
				t.Fatalf("%s: %v", stmt.SQL, err)
			}
		}

		if exists, _ := session.typeExists(t.Context(), "orphan"); exists {
			t.Error("DropRetired left the orphaned owned type behind")
		}

		if exists, _ := session.typeExists(t.Context(), used.typeName); !exists {
			t.Errorf("DropRetired dropped the owned type %q a column still uses", used.typeName)
		}
	})
}

func TestAUserSharedEnumTypeIsNeverAlteredOrDropped(t *testing.T) {
	eachMajor(t, func(t *testing.T, session *pgConn) {
		exec(t, session, `CREATE TYPE "status" AS ENUM ('a', 'b')`)
		exec(t, session, `CREATE TABLE "t1" ("s" "status")`)
		exec(t, session, `CREATE TABLE "t2" ("s" "status")`)

		snapshot := introspect(t, session)
		for _, table := range []string{"t1", "t2"} {
			column := columnIn(t, tableIn(t, snapshot, table), "s")
			if logical, _ := column.Type.Logical(); logical.String() != "enum(a,b)" {
				t.Errorf("%s.s reads back as %s, want the shared enum", table, column.Type)
			}
		}

		applyEnum(t, session, ir.Operations{ir.AlterColumn{Table: "t1", Column: "s",
			Type: probePointer(enumType(t, "a", "b", "c")),
			From: &ir.ColumnState{Type: probePointer(enumType(t, "a", "b"))}}})

		if exists, _ := session.typeExists(t.Context(), "status"); !exists {
			t.Fatal("migr dropped the user's shared enum type")
		}

		one, _ := session.liveColumnOf(t.Context(), "t1", "s")
		if one.typeName == "status" {
			t.Error("migr changed labels on the shared type rather than rebuilding to an owned one")
		}

		if one.owned != true {
			t.Error("the rebuilt column's type is not owned by migr")
		}

		two := columnIn(t, tableIn(t, introspect(t, session), "t2"), "s")
		if logical, _ := two.Type.Logical(); logical.String() != "enum(a,b)" {
			t.Errorf("t2.s changed to %s, and migr must not touch the shared type", two.Type)
		}

		altered := columnIn(t, tableIn(t, introspect(t, session), "t1"), "s")
		if logical, _ := altered.Type.Logical(); logical.String() != "enum(a,b,c)" {
			t.Errorf("t1.s reads back as %s after the rebuild", altered.Type)
		}
	})
}

package drivertest

import (
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

// rawFixture is a SQL comment rather than a statement, so no engine SQL is authored above a
// driver package (CLAUDE.md invariant #3) and no golden file can be mistaken for real DDL.
const rawFixture = "-- a raw statement, passed through verbatim"

// Variant is an operation whose payload rather than its kind decides what a driver compiles, golden-filed apart.
type Variant struct {
	// Label names the variant in its golden file, add_index.partial.sql, and in its lock-table row.
	Label string
	// Op is the operation compiled.
	Op ir.Operation
}

// Variants returns the payloads compiled apart from their kind's representative, each a shape an engine may refuse alone.
func Variants() []Variant {
	return []Variant{
		{Label: "partial", Op: ir.AddIndex{Table: "users", Name: "idx_users_live_email",
			Columns: []string{"email"}, Where: "created_at IS NOT NULL"}},
		{Label: "expression", Op: ir.AddIndex{Table: "users", Name: "idx_users_id_email",
			Keys: []ir.IndexKey{{Column: "id"}, {Expression: "lower(email)"}}}},
		{Label: "unique_partial", Op: ir.AddIndex{Table: "users", Name: "uq_users_live_email",
			Columns: []string{"email"}, Where: "created_at IS NOT NULL", Unique: true}},
		{Label: "unique_expression", Op: ir.AddIndex{Table: "users", Name: "uq_users_email_lower",
			Keys: []ir.IndexKey{{Expression: "lower(email)"}}, Unique: true}},
		{Label: "generated_stored", Op: ir.AddColumn{Table: "users", Column: ir.Column{
			Name: "email_domain", Type: typeOf("string(255)"), Nullable: true,
			Generated: &ir.Generated{Expression: "lower(email)", Storage: ir.StorageStored}}}},
		{Label: "generated_virtual", Op: ir.AddColumn{Table: "users", Column: ir.Column{
			Name: "email_lower", Type: typeOf("string(255)"), Nullable: true,
			Generated: &ir.Generated{Expression: "lower(email)", Storage: ir.StorageVirtual}}}},
		{Label: "identity", Op: ir.CreateTable{Table: "tickets", Columns: []ir.Column{
			{Name: "id", Type: typeOf("int64"), Identity: ir.IdentityByDefault},
			{Name: "title", Type: typeOf("string(255)")},
		}, PrimaryKey: []string{"id"}}},
		{Label: "identity_always", Op: ir.CreateTable{Table: "tickets", Columns: []ir.Column{
			{Name: "id", Type: typeOf("int64"), Identity: ir.IdentityAlways},
			{Name: "title", Type: typeOf("string(255)")},
		}, PrimaryKey: []string{"id"}}},
		{Label: "identity_added", Op: ir.AddColumn{Table: "users", Column: ir.Column{
			Name: "number", Type: typeOf("int64"), Identity: ir.IdentityByDefault}}},
		{Label: "enum", Op: ir.AddColumn{Table: "users", Column: ir.Column{
			Name: "status", Type: typeOf("enum(active,banned)"), Default: ir.Literal("active")}}},
		{Label: "enum_append", Op: ir.AlterColumn{Table: "users", Column: "status",
			Type: pointerTo(typeOf("enum(active,banned,deleted)")),
			From: &ir.ColumnState{Type: pointerTo(typeOf("enum(active,banned)"))}}},
		{Label: "enum_remove", Op: ir.AlterColumn{Table: "users", Column: "status",
			Type: pointerTo(typeOf("enum(active)")),
			From: &ir.ColumnState{Type: pointerTo(typeOf("enum(active,banned)"))}}},
		{Label: "defaults", Op: ir.CreateSequence{Sequence: "ticket_numbers"}},
		{Label: "descending", Op: ir.CreateSequence{Sequence: "countdown",
			SequenceDef: ir.SequenceDef{Increment: new(int64(-1))}}},
		{Label: "default_version", Op: ir.CreateExtension{Extension: "pgcrypto"}},
	}
}

// Operations returns one representative operation per kind, in the order the IR declares them.
func Operations(driver string) ir.Operations {
	ops := ir.Operations{
		ir.CreateTable{
			Table: "users",
			Columns: []ir.Column{
				{Name: "id", Type: typeOf("uuid")},
				{Name: "email", Type: typeOf("string(255)")},
				{
					Name:     "created_at",
					Type:     typeOf("timestamptz"),
					Nullable: true,
					Default:  ir.Call(ir.FuncCurrentTimestamp),
				},
			},
			PrimaryKey: []string{"id"},
		},
		ir.DropTable{Table: "users"},
		ir.RenameTable{From: "users", To: "accounts"},
		ir.AddColumn{Table: "users", Column: ir.Column{
			Name:     "nickname",
			Type:     typeOf("string(64)"),
			Nullable: true,
			Default:  ir.Literal("anonymous"),
		}},
		ir.DropColumn{Table: "users", Column: "nickname"},
		ir.RenameColumn{Table: "users", From: "email", To: "email_address"},
		ir.AlterColumn{
			Table:    "users",
			Column:   "email",
			Type:     pointerTo(typeOf("string(512)")),
			Nullable: pointerTo(true),
		},
		ir.AddIndex{Table: "users", Name: "idx_users_email", Columns: []string{"email"}},
		ir.DropIndex{Table: "users", Name: "idx_users_email"},
		ir.AddForeignKey{
			Table:             "orders",
			Name:              "fk_orders_user",
			Columns:           []string{"user_id"},
			ReferencesTable:   "users",
			ReferencesColumns: []string{"id"},
			OnDelete:          ir.ActionCascade,
			OnUpdate:          ir.ActionRestrict,
		},
		ir.DropForeignKey{Table: "orders", Name: "fk_orders_user"},
		ir.AddUnique{Table: "users", Name: "uq_users_email", Columns: []string{"email"}},
		ir.DropUnique{Table: "users", Name: "uq_users_email"},
		ir.AddCheck{Table: "orders", Name: "ck_orders_total", Expression: "total >= 0"},
		ir.DropCheck{Table: "orders", Name: "ck_orders_total"},
		ir.AddPrimaryKey{Table: "legacy", Name: "pk_legacy", Columns: []string{"id"}},
		ir.DropPrimaryKey{Table: "legacy", Name: "pk_legacy"},
		ir.CreateView{View: "active_users", Query: "SELECT id FROM users WHERE active"},
		ir.DropView{View: "active_users"},
		ir.SetComment{Table: "users", Column: "email", Comment: new("where receipts go, o'clock"),
			From: &ir.CommentDef{Comment: new("the login")}},
		ir.CreateSequence{Sequence: "invoice_numbers", SequenceDef: ir.SequenceDef{
			Start: new(int64(1000)), Increment: new(int64(5)), Max: new(int64(999999)),
			Cache: new(int64(20)), Cycle: true}},
		ir.DropSequence{Sequence: "invoice_numbers"},
		ir.AlterSequence{Sequence: "invoice_numbers", Set: ir.SequenceDef{Increment: new(int64(10)),
			Min: new(int64(100))}, From: &ir.SequenceDef{}},
		ir.CreateExtension{Extension: "hstore", ExtensionDef: ir.ExtensionDef{Version: new("1.4")}},
		ir.DropExtension{Extension: "hstore", From: &ir.ExtensionDef{Version: new("1.4")}},
		ir.Raw{Driver: driver, SQL: rawFixture},
		ir.DataCopy{From: "users", To: "users_archive", Columns: []ir.CopyColumn{
			{From: "id", To: "id"}, {From: "email", To: "email_address"},
		}},
		ir.DataBackfill{Table: "users", Column: "nickname", Type: typeOf("string(64)"),
			Value: ir.Literal("anonymous")},
		ir.DataTransform{Table: "users", Column: "email_key", Type: typeOf("string(255)"),
			From: "email", Function: ir.TransformLower},
	}

	return ops
}

// typeOf returns a logical type by its canonical spelling, or the zero Type if it is misspelled.
func typeOf(spelling string) schema.Type {
	typ, _ := schema.Parse(spelling)

	return typ
}

// pointerTo returns a pointer to a value, for the operation fields that are tri-state.
func pointerTo[T any](v T) *T {
	return &v
}

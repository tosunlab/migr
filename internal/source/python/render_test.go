package python

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/migration"
	"github.com/tosunlab/migr/internal/schema"
)

// A renderer that writes syntactically valid Python the SDK then reads as a different migration is no
// renderer, so this proves meaning rather than shape: it runs what Render writes through the real SDK,
// captures the operations up emits, and holds the IR they encode to byte-for-byte what ir.Marshal
// makes of the operations rendered. It is untagged and skips out loud without python3 or the SDK
// source, the way internal/source/typescript's typecheck test skips without its toolchain.

func TestWhatItRendersEncodesTheSameIRThroughTheRealSDK(t *testing.T) {
	ops := everyOperation(t)

	body, err := Render(sampleMigration(t), ops, nil)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}

	want, err := ir.Marshal(ops)
	if err != nil {
		t.Fatalf("marshaling the operations rendered: %v", err)
	}

	got := roundTrip(t, body, "up")

	if got != string(want) {
		t.Errorf("the SDK read a different migration from what was rendered:\n got %s\nwant %s\n\n"+
			"what was rendered:\n%s", got, want, body)
	}

	t.Log("Three languages, one IR: a chain the SDK accepts that encoded other bytes would be a")
	t.Log("renderer that writes a migration an author did not mean, which byte-for-byte catches.")
}

func TestTheCreateTemplateRunsBothDirectionsThroughTheRealSDK(t *testing.T) {
	for _, one := range []struct{ direction, op string }{
		{"up", `"op":"create_table"`},
		{"down", `"op":"drop_table"`},
	} {
		got := roundTrip(t, Template, one.direction)

		if !strings.Contains(got, one.op) {
			t.Errorf("the template's %s did not emit %s through the SDK, got: %q",
				one.direction, one.op, got)
		}
	}

	t.Log("The template migr create writes is a working example, not an empty skeleton, so every")
	t.Log("call it shows is one the SDK accepts -- a sample that drifted from the API would fail")
	t.Log("here rather than in the first migration an author copied it into.")
}

// roundTrip loads one migration module through the real SDK and returns the IR the named direction encodes.
func roundTrip(t *testing.T, body, direction string) string {
	t.Helper()

	python := requireSDKPython(t)

	dir := t.TempDir()
	rendered := filepath.Join(dir, "20260727T153000_rendered.py")
	harness := filepath.Join(dir, "harness.py")

	write(t, rendered, body)
	write(t, harness, roundTripHarness)

	run := exec.Command(python, harness, rendered, direction)
	run.Env = append(os.Environ(), "PYTHONPATH="+sdkSource(t))

	out, err := run.CombinedOutput()
	if err != nil {
		t.Fatalf("running what this renders through the SDK: %v\n%s\n\nwhat was rendered:\n%s",
			err, out, body)
	}

	return strings.TrimRight(string(out), "\n")
}

// sdkSource resolves this repository's own migr package source, which a round trip puts on the path.
func sdkSource(t *testing.T) string {
	t.Helper()

	src, err := filepath.Abs(filepath.Join("..", "..", "..", "sdk", "python", "src"))
	if err != nil {
		t.Fatalf("resolving the SDK source: %v", err)
	}

	return src
}

// requireSDKPython returns a python3 new enough to run the SDK, skipping out loud when there is none.
func requireSDKPython(t *testing.T) string {
	t.Helper()

	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skipf("no python3 to run what this renders through the SDK: %v", err)
	}

	reported, err := exec.Command(python, "-c",
		"import sys; print('%d.%d' % sys.version_info[:2])").Output()
	if err != nil {
		t.Skipf("python3 would not report its version, so the SDK cannot be run through it: %v", err)
	}

	if !atLeast311(strings.TrimSpace(string(reported))) {
		t.Skipf("python3 is %s, and the SDK needs 3.11 or newer, so this skips rather than fails",
			strings.TrimSpace(string(reported)))
	}

	if _, err := os.Stat(filepath.Join(sdkSource(t), "migr")); err != nil {
		t.Skipf("the python SDK source is not present to run what this renders through: %v", err)
	}

	return python
}

// atLeast311 reports whether a "major.minor" version is 3.11 or newer, which is the SDK's floor.
func atLeast311(version string) bool {
	var major, minor int
	if _, err := fmt.Sscanf(version, "%d.%d", &major, &minor); err != nil {
		return false
	}

	return major > 3 || (major == 3 && minor >= 11)
}

// roundTripHarness loads a rendered migration, captures up's operations, and prints their canonical IR.
const roundTripHarness = `import importlib.util
import json
import sys

from migr import Call, new_schema


class _Signal:
    def aborted(self):
        return False

    def throw_if_aborted(self):
        return None


class _Host:
    def __init__(self):
        self.documents = []

    def call(self, method, params, signal):
        if method != "host.schema.apply":
            raise RuntimeError("the rendered migration asked the host for " + method)
        self.documents.extend(params["operations"])
        return {"recorded": len(params["operations"])}

    def notify(self, method, params):
        return None


def main():
    direction = sys.argv[2] if len(sys.argv) > 2 else "up"

    spec = importlib.util.spec_from_file_location("_rendered", sys.argv[1])
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)

    host = _Host()
    window = new_schema(Call(migration="rendered", direction=direction, mode="apply", signal=_Signal()), host)
    getattr(module, direction)(window)
    window.seal()

    sys.stdout.write(json.dumps(host.documents, ensure_ascii=False, separators=(",", ":")))


main()
`

func TestRenderingReadsAsTheChainTheTemplateShows(t *testing.T) {
	body, err := Render(sampleMigration(t), ir.Operations{
		ir.CreateTable{Table: "users", Columns: []ir.Column{
			{Name: "id", Type: typ(t, "uuid")},
			{Name: "nickname", Type: typ(t, "text"), Nullable: true, Default: ir.Literal("")},
		}, PrimaryKey: []string{"id"}},
	}, nil)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}

	for _, want := range []string{
		`s.create_table("users")`,
		`.column("id", t.uuid())`,
		`.column("nickname", t.text()).null().default(literal(""))`,
		`.primary_key("id")`,
		".apply()",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("what it renders does not read %q:\n%s", want, body)
		}
	}

	t.Log("The template shows exactly this shape, which is what makes a generated migration one an")
	t.Log("author can read and edit rather than one they would rewrite.")
}

func TestADeclaredSquashRendersAReplacesMember(t *testing.T) {
	body, err := Render(sampleMigration(t), ir.Operations{
		ir.CreateTable{Table: "users", Columns: []ir.Column{
			{Name: "id", Type: typ(t, "uuid")},
		}, PrimaryKey: []string{"id"}},
	}, []string{"20260101T000000", "20260102T000000"})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}

	if !strings.Contains(body, `replaces = ["20260101T000000", "20260102T000000"]`) {
		t.Errorf("a declared squash rendered no replaces member:\n%s", body)
	}

	if strings.Index(body, "replaces =") > strings.Index(body, "def up(s)") {
		t.Errorf("the replaces member is not before up:\n%s", body)
	}
}

func TestNoDeclaredSquashRendersNoReplacesMember(t *testing.T) {
	ops := ir.Operations{ir.CreateTable{Table: "users", Columns: []ir.Column{
		{Name: "id", Type: typ(t, "uuid")},
	}, PrimaryKey: []string{"id"}}}

	with, err := Render(sampleMigration(t), ops, nil)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}

	empty, err := Render(sampleMigration(t), ops, []string{})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}

	if with != empty || strings.Contains(with, "replaces =") {
		t.Error("a migration declaring no squash rendered a replaces member")
	}
}

func TestInt64ArgumentsCarryNoLanguageSpecificSuffix(t *testing.T) {
	body, err := Render(sampleMigration(t), ir.Operations{
		ir.CreateSequence{Sequence: "invoice_numbers", SequenceDef: schema.SequenceDef{
			Start: pointerTo(int64(1000))}},
	}, nil)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}

	if !strings.Contains(body, "1000") || strings.Contains(body, "1000n") {
		t.Log("TypeScript writes a wide integer as 1000n; Python's int needs no suffix, so a port")
		t.Log("that copied the suffix would write source the interpreter refuses.")
		t.Errorf("a sequence start is not written as a plain Python int:\n%s", body)
	}
}

func TestItRefusesTheOneOperationNoSourceExpresses(t *testing.T) {
	if _, err := Render(sampleMigration(t), ir.Operations{
		ir.Raw{Driver: "sqlite", SQL: "ANALYZE"},
	}, nil); err == nil {
		t.Error("rendering engine SQL as a schema builder chain reported success")
	}
}

// everyOperation is one of each kind a differ emits, which is every kind but raw.
func everyOperation(t *testing.T) ir.Operations {
	t.Helper()

	return ir.Operations{
		ir.CreateTable{Table: "users", Columns: []ir.Column{
			{Name: "id", Type: typ(t, "uuid")},
			{Name: "email", Type: typ(t, "string(255)"), Comment: pointerTo("where receipts go")},
			{Name: "note", Type: typ(t, "text"), Nullable: true, Default: ir.Literal("")},
			{Name: "seen", Type: typ(t, "timestamptz"), Nullable: true,
				Default: ir.Call(ir.FuncCurrentTimestamp)},
			{Name: "rate", Type: typ(t, "decimal(10,2)"), Nullable: true},
			{Name: "tags", Type: typ(t, "array(string(8))"), Nullable: true},
			{Name: "mood", Type: typ(t, "enum(up,down)"), Nullable: true},
			{Name: "small", Type: typ(t, "int16"), Nullable: true},
			{Name: "mid", Type: typ(t, "int32"), Nullable: true},
			{Name: "big", Type: typ(t, "int64"), Nullable: true},
			{Name: "ratio", Type: typ(t, "float32"), Nullable: true},
			{Name: "amount", Type: typ(t, "float64"), Nullable: true},
			{Name: "live", Type: typ(t, "bool"), Nullable: true},
			{Name: "doc", Type: typ(t, "json"), Nullable: true},
			{Name: "stamp", Type: typ(t, "timestamp"), Nullable: true},
			{Name: "day", Type: typ(t, "date"), Nullable: true},
			{Name: "clock", Type: typ(t, "time"), Nullable: true},
			{Name: "blob", Type: typ(t, "binary"), Nullable: true},
			{Name: "worth", Type: typ(t, "int64"), Nullable: true,
				Generated: &ir.Generated{Expression: "big * small", Storage: ir.StorageStored}},
			{Name: "serial_no", Type: typ(t, "int64"), Identity: ir.IdentityByDefault},
		}, PrimaryKey: []string{"id"}, Comment: pointerTo("everyone who can sign in")},
		ir.RenameTable{From: "users", To: "accounts"},
		ir.AddColumn{Table: "accounts", Column: ir.Column{Name: "plan",
			Type: typ(t, "string(32)"), Nullable: true, Default: ir.Literal("free"),
			Comment: pointerTo("the tier")}},
		ir.AddColumn{Table: "accounts", Column: ir.Column{Name: "initials",
			Type: typ(t, "string(4)"), Nullable: true,
			Generated: &ir.Generated{Expression: "left(email, 1)", Storage: ir.StorageVirtual}}},
		ir.AddColumn{Table: "accounts", Column: ir.Column{Name: "counter",
			Type: typ(t, "int64"), Identity: ir.IdentityAlways}},
		ir.RenameColumn{Table: "accounts", From: "note", To: "memo"},
		ir.AlterColumn{Table: "accounts", Column: "memo",
			Type: typePointer(t, "string(512)"), Nullable: pointerTo(false),
			Default: ir.Literal("none"),
			From: &ir.ColumnState{Type: typePointer(t, "text"), Nullable: pointerTo(true),
				Default: ir.Literal("")}},
		ir.AlterColumn{Table: "accounts", Column: "plan", DropDefault: true,
			From: &ir.ColumnState{Default: ir.Literal("free")}},
		ir.AlterColumn{Table: "accounts", Column: "live", Default: ir.Literal("1"),
			From: &ir.ColumnState{NoDefault: true}},
		ir.AddIndex{Table: "accounts", Name: "accounts_email_idx", Columns: []string{"email"}},
		ir.AddIndex{Table: "accounts", Name: "accounts_live_email_uq", Columns: []string{"email"},
			Where: "deleted_at IS NULL", Unique: true},
		ir.AddIndex{Table: "accounts", Name: "accounts_lower_email_idx",
			Keys: []ir.IndexKey{{Column: "id"}, {Expression: "lower(email)"}}},
		ir.AddUnique{Table: "accounts", Name: "accounts_email_key", Columns: []string{"email"}},
		ir.AddCheck{Table: "accounts", Name: "accounts_live", Expression: "live is not null"},
		ir.AddPrimaryKey{Table: "accounts", Name: "accounts_pkey", Columns: []string{"id"}},
		ir.AddForeignKey{Table: "accounts", Name: "accounts_self_fk", Columns: []string{"id"},
			ReferencesTable: "accounts", ReferencesColumns: []string{"id"},
			OnDelete: ir.ActionCascade, OnUpdate: ir.ActionSetNull},
		ir.SetComment{Table: "accounts", Comment: pointerTo("everyone who can sign in"),
			From: &ir.CommentDef{}},
		ir.SetComment{Table: "accounts", Column: "email",
			Comment: pointerTo("where receipts go"), From: &ir.CommentDef{Comment: pointerTo("the login")}},
		ir.SetComment{Table: "accounts", Column: "plan",
			From: &ir.CommentDef{Comment: pointerTo("the tier")}},
		ir.CreateSequence{Sequence: "invoice_numbers", SequenceDef: schema.SequenceDef{
			Start: pointerTo(int64(1000)), Increment: pointerTo(int64(5)),
			Max: pointerTo(int64(9000)), Cache: pointerTo(int64(20)), Cycle: true}},
		ir.AlterSequence{Sequence: "invoice_numbers",
			Set:  schema.SequenceDef{Start: pointerTo(int64(1000)), Max: pointerTo(int64(9000))},
			From: &schema.SequenceDef{Start: pointerTo(int64(1000)), Cache: pointerTo(int64(20))}},
		ir.DropSequence{Sequence: "invoice_numbers",
			From: &schema.SequenceDef{Start: pointerTo(int64(1000)), Cache: pointerTo(int64(20))}},
		ir.CreateExtension{Extension: "hstore",
			ExtensionDef: schema.ExtensionDef{Version: pointerTo("1.4")}},
		ir.CreateExtension{Extension: "pgcrypto"},
		ir.DropExtension{Extension: "hstore",
			From: &schema.ExtensionDef{Version: pointerTo("1.4")}},
		ir.DropExtension{Extension: "pgcrypto", From: &schema.ExtensionDef{}},
		ir.DropIndex{Table: "accounts", Name: "accounts_email_idx",
			From: &ir.IndexDef{Columns: []string{"email"}}},
		ir.DropIndex{Table: "accounts", Name: "accounts_live_email_uq",
			From: &ir.IndexDef{Keys: []ir.IndexKey{{Expression: "lower(email)"}},
				Where: "deleted_at IS NULL", Unique: true}},
		ir.DropUnique{Table: "accounts", Name: "accounts_email_key",
			From: &ir.ColumnsDef{Columns: []string{"email"}}},
		ir.DropCheck{Table: "accounts", Name: "accounts_live",
			From: &ir.CheckDef{Expression: "live is not null"}},
		ir.DropPrimaryKey{Table: "accounts", Name: "accounts_pkey",
			From: &ir.ColumnsDef{Columns: []string{"id"}}},
		ir.DropForeignKey{Table: "accounts", Name: "accounts_self_fk",
			From: &ir.ForeignKeyDef{Columns: []string{"id"}, ReferencesTable: "accounts",
				ReferencesColumns: []string{"id"}, OnDelete: ir.ActionCascade,
				OnUpdate: ir.ActionSetNull}},
		ir.DropColumn{Table: "accounts", Column: "rate",
			From: &ir.Column{Name: "rate", Type: typ(t, "decimal(10,2)"), Nullable: true,
				Comment: pointerTo("what it costs")}},
		ir.DropColumn{Table: "accounts", Column: "worth",
			From: &ir.Column{Name: "worth", Type: typ(t, "int64"), Nullable: true,
				Generated: &ir.Generated{Expression: "big * small", Storage: ir.StorageStored}}},
		ir.DropColumn{Table: "accounts", Column: "serial_no",
			From: &ir.Column{Name: "serial_no", Type: typ(t, "int64"), Identity: ir.IdentityByDefault}},
		ir.CreateView{View: "live_accounts", Query: "SELECT id FROM accounts"},
		ir.CreateView{View: "live_accounts", Query: "SELECT id, email FROM accounts",
			OrReplace: true, From: &ir.ViewDef{Query: "SELECT id FROM accounts"}},
		ir.DropView{View: "live_accounts",
			From: &ir.ViewDef{Query: "SELECT id, email FROM accounts"}},
		ir.DropTable{Table: "accounts", From: &ir.TableDef{
			Columns: []ir.Column{
				{Name: "id", Type: typ(t, "uuid")},
				{Name: "email", Type: typ(t, "string(255)"), Nullable: true,
					Default: ir.Call(ir.FuncUUID), Comment: pointerTo("where receipts go")},
				{Name: "initials", Type: typ(t, "string(4)"), Nullable: true,
					Generated: &ir.Generated{Expression: "left(email, 1)", Storage: ir.StorageVirtual}},
			},
			PrimaryKey: []string{"id"},
			Comment:    pointerTo("everyone who can sign in"),
		}},
	}
}

// sampleMigration parses the filename a rendered migration carries its name from.
func sampleMigration(t *testing.T) migration.Migration {
	t.Helper()

	m, err := migration.Parse("20260727T153000_close_the_gap.py")
	if err != nil {
		t.Fatalf("parsing the sample migration: %v", err)
	}

	return m
}

// typ parses one of these fixtures' logical types, which are all written out in this package.
func typ(t *testing.T, spelling string) schema.Type {
	t.Helper()

	parsed, err := schema.Parse(spelling)
	if err != nil {
		t.Fatalf("Parse(%q): %v", spelling, err)
	}

	return parsed
}

// typePointer returns a pointer to a parsed logical type, which an alteration states.
func typePointer(t *testing.T, spelling string) *schema.Type {
	t.Helper()

	parsed := typ(t, spelling)

	return &parsed
}

// pointerTo returns a pointer to a value, which is how an alteration states a changed attribute.
func pointerTo[T any](v T) *T { return &v }

// write puts one file where a test needs it, failing the test rather than the code under it.
func write(t *testing.T, path, content string) {
	t.Helper()

	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("writing %s: %v", path, err)
	}
}

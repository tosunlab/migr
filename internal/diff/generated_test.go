package diff

import (
	"slices"
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

func TestAGeneratedColumnArrivesComputingAndLeavesRecordingWhatItComputed(t *testing.T) {
	ops, _ := Diff(users(t), computedUsers(t, "lower(email)", true), Renames{})

	added, ok := ops[0].(ir.AddColumn)
	if len(ops) != 1 || !ok || added.Column.Generated == nil ||
		*added.Column.Generated != (ir.Generated{Expression: "lower(email)", Storage: ir.StorageStored}) {
		t.Fatalf("Diff returned %v, want one add_column carrying the stored expression", ops)
	}

	gone, _ := Diff(computedUsers(t, "lower(email)", false), users(t), Renames{})

	dropped, ok := gone[0].(ir.DropColumn)
	if !ok || dropped.From == nil || dropped.From.Generated == nil || dropped.From.Generated.Storage != ir.StorageVirtual {
		t.Errorf("Diff returned %v, want a drop_column recording the virtual expression", gone)
	}
}

func TestAChangeToWhatOrWhereAColumnComputesIsRefusedRatherThanAltered(t *testing.T) {
	for name, to := range map[string]schema.Snapshot{
		"its expression": computedUsers(t, "upper(email)", true),
		"its storage":    computedUsers(t, "lower(email)", false),
	} {
		ops, refused := Diff(computedUsers(t, "lower(email)", true), to, Renames{})
		if len(ops) != 0 || len(refused) != 1 || !strings.Contains(refused[0].Describe(), "email_lower") {
			t.Errorf("changing %s proposed %v and refused %v, want one refusal naming the column", name, ops, refused)
			t.Log("No engine alters a generated column in place, and this order cannot replace one by name.")
		}
	}
}

func TestAColumnAKeptGeneratedColumnComputesFromIsNeitherRenamedNorDropped(t *testing.T) {
	renamed := changed(computedUsers(t, "lower(email)", true), "users", func(table schema.Table) schema.Table {
		return rewriting(table, "email", func(column schema.Column) schema.Column {
			column.Name = "mail"

			return column
		})
	})

	_, refused := Diff(computedUsers(t, "lower(email)", true), renamed,
		Renames{Columns: []ColumnRename{{Table: "users", From: "email", To: "mail"}}})
	if !refusedNaming(refused, "email_lower") {
		t.Errorf("renaming a column a generated one computes from refused %v, want a refusal naming it", refused)
		t.Log("PostgreSQL and SQLite rewrite the expression and MySQL refuses the rename.")
	}

	dropped := changed(computedUsers(t, "lower(note)", true), "users", func(table schema.Table) schema.Table {
		return withoutColumn(table, "note")
	})

	ops, refused := Diff(computedUsers(t, "lower(note)", true), dropped, Renames{})
	if len(ops) != 0 || !refusedNaming(refused, "email_lower") {
		t.Errorf("dropping a column a kept generated one computes from proposed %v and refused %v", ops, refused)
	}
}

func refusedNaming(refused []Refusal, name string) bool {
	for _, one := range refused {
		if strings.Contains(one.Describe(), name) {
			return true
		}
	}

	return false
}

func TestAGeneratedColumnIsAddedAfterAndDroppedBeforeWhatItComputesFromWhateverTheirNames(t *testing.T) {
	computing := func(t *testing.T) schema.Snapshot {
		return changed(users(t), "users", func(table schema.Table) schema.Table {
			table = withColumn(table, schema.Column{Name: "zz_source", Type: exact(t, "text"), Nullable: true})
			table = withColumn(table, schema.Column{Name: "b_shout", Type: exact(t, "text"), Nullable: true,
				Generated: &schema.Generated{Expression: "upper(a_quiet)", Stored: true}})

			return withColumn(table, schema.Column{Name: "a_quiet", Type: exact(t, "text"), Nullable: true,
				Generated: &schema.Generated{Expression: "lower(zz_source)", Stored: true}})
		})
	}

	ops, _ := Diff(users(t), computing(t), Renames{})
	if got := addedNames(ops); !slices.Equal(got, []string{"zz_source", "a_quiet", "b_shout"}) {
		t.Errorf("columns were added in the order %v, want each after what it computes from", got)
		t.Log("Alphabetical, a_quiet would be added before zz_source, which every engine refuses.")
	}

	gone, _ := Diff(computing(t), users(t), Renames{})
	if got := droppedNames(gone); !slices.Equal(got, []string{"b_shout", "a_quiet", "zz_source"}) {
		t.Errorf("columns were dropped in the order %v, want each before what it computes from", got)
	}

	created, _ := Diff(empty(), computing(t), Renames{})
	table := created[0].(ir.CreateTable)
	names := make([]string, 0, len(table.Columns))
	for _, column := range table.Columns {
		names = append(names, column.Name)
	}

	if !slices.Equal(names[len(names)-2:], []string{"a_quiet", "b_shout"}) {
		t.Errorf("create_table declares %v, want generated columns last, each after the one it reads", names)
		t.Log("MySQL and MariaDB refuse a generated column reading one declared after it.")
	}
}

func addedNames(ops ir.Operations) []string {
	var names []string
	for _, op := range ops {
		if added, ok := op.(ir.AddColumn); ok {
			names = append(names, added.Column.Name)
		}
	}

	return names
}

func droppedNames(ops ir.Operations) []string {
	var names []string
	for _, op := range ops {
		if dropped, ok := op.(ir.DropColumn); ok {
			names = append(names, dropped.Column)
		}
	}

	return names
}

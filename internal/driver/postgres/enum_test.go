package postgres

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/tosunlab/migr/internal/capability"
	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/ir"
)

func TestOnlyInsertionsIsTrueForInsertionsAloneAndFalseForNoChange(t *testing.T) {
	for _, tc := range []struct {
		old, next []string
		want      bool
	}{
		{[]string{"a", "b"}, []string{"a", "x", "b"}, true},
		{[]string{"a", "b"}, []string{"a", "b", "c"}, true},
		{[]string{"a", "b"}, []string{"a", "b"}, false},
		{[]string{"a", "b"}, []string{"a"}, false},
		{[]string{"a", "b"}, []string{"b", "a"}, false},
		{[]string{"a", "b"}, []string{"a", "x"}, false},
	} {
		if got := onlyInsertions(tc.old, tc.next); got != tc.want {
			t.Errorf("onlyInsertions(%v, %v) = %v, want %v", tc.old, tc.next, got, tc.want)
		}
	}
}

func TestAnOwnedEnumTypeNameEndsInEnumFitsAndKeepsItsRunesWhole(t *testing.T) {
	if got := baseTypeName("orders", "state"); got != "orders_state_enum" {
		t.Errorf("baseTypeName = %q, want orders_state_enum", got)
	}

	long := baseTypeName(strings.Repeat("a", 80), "state")
	if !strings.HasSuffix(long, enumSuffix) || len(long) > maxIdentifier-suffixRoom {
		t.Errorf("a long name is %q (%d bytes)", long, len(long))
	}

	multibyte := baseTypeName(strings.Repeat("é", 40), "x")
	if !utf8.ValidString(multibyte) {
		t.Errorf("a multibyte name was cut mid-rune: %q", multibyte)
	}
}

func TestDefaultNamesInsertedFlagsANewLabelDefault(t *testing.T) {
	label := func(v string) *ir.Default { return ir.Literal(v) }

	if !defaultNamesInserted(label("c"), []string{"a", "b"}, []string{"a", "b", "c"}) {
		t.Error("a default naming a newly added label was not flagged")
	}

	if defaultNamesInserted(label("a"), []string{"a", "b"}, []string{"a", "b", "c"}) {
		t.Error("a default naming an existing label was flagged")
	}
}

func TestAGeneratedEnumColumnIsRefused(t *testing.T) {
	refusal := refusalFor(t, ir.AddColumn{Table: "t", Column: ir.Column{
		Name: "s", Type: mustType(t, "enum(a,b)"), Nullable: true,
		Generated: &ir.Generated{Expression: "'a'", Storage: ir.StorageStored}}})

	if !strings.Contains(refusal.Reason, "generated enum") {
		t.Errorf("the refusal %q does not name a generated enum column", refusal.Reason)
	}
}

func TestAnOverlongEnumColumnNameIsRefusedRatherThanDeferred(t *testing.T) {
	tooLong := strings.Repeat("a", maxIdentifier+1)

	if _, err := compile(ir.AddColumn{Table: "t", Column: ir.Column{
		Name: tooLong, Type: mustType(t, "enum(a,b)"), Nullable: true}}); errors.Is(err, driver.ErrNeedsSession) {
		t.Error("an overlong enum column name was deferred rather than refused")
	}
}

func TestTheAppendVerdictIsNotLoweredWhenTheDefaultNamesANewLabel(t *testing.T) {
	heldDefault := ir.AlterColumn{Table: "t", Column: "s",
		Type:    ptr(mustType(t, "enum(draft,live,gone,held)")),
		Default: ir.Literal("held"),
		From:    &ir.ColumnState{Type: ptr(mustType(t, "enum(draft,live,gone)"))}}

	if enumAlterVerdict(heldDefault).Condition() != "" {
		t.Error("the verdict was lowered, but Expand rebuilds when the default names a label the " +
			"same transaction adds (55P04)")
	}

	liveDefault := ir.AlterColumn{Table: "t", Column: "s",
		Type:    ptr(mustType(t, "enum(draft,live,gone,held)")),
		Default: ir.Literal("live"),
		From:    &ir.ColumnState{Type: ptr(mustType(t, "enum(draft,live,gone)"))}}

	if enumAlterVerdict(liveDefault).Condition() == "" {
		t.Error("a default naming a label the type already has should still lower to the append cost")
	}
}

func TestTheAppendVerdictCoversASetNotNullBesideIt(t *testing.T) {
	notNull := false
	appendNotNull := ir.AlterColumn{Table: "t", Column: "s",
		Type: ptr(mustType(t, "enum(a,b,c)")), Nullable: &notNull,
		From: &ir.ColumnState{Type: ptr(mustType(t, "enum(a,b)"))}}

	if got := enumAlterVerdict(appendNotNull).Lowest(); got != capability.LongExclusive {
		t.Errorf("append + SET NOT NULL lowers to %s, want long_exclusive for the table scan", got)
	}

	plainAppend := ir.AlterColumn{Table: "t", Column: "s",
		Type: ptr(mustType(t, "enum(a,b,c)")),
		From: &ir.ColumnState{Type: ptr(mustType(t, "enum(a,b)"))}}

	if got := enumAlterVerdict(plainAppend).Lowest(); got != capability.BriefExclusive {
		t.Errorf("a plain append lowers to %s, want brief_exclusive", got)
	}

	noChange := ir.AlterColumn{Table: "t", Column: "s",
		Type: ptr(mustType(t, "enum(a,b)")), Nullable: &notNull,
		From: &ir.ColumnState{Type: ptr(mustType(t, "enum(a,b)"))}}

	if noChange := enumAlterVerdict(noChange); noChange.Condition() != "" {
		t.Error("an alter with no label change was lowered as if it appended")
	}
}

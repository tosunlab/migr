package mysql

import (
	"errors"
	"strings"
	"testing"

	lib "github.com/go-sql-driver/mysql"

	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

// reported builds the error the library reports for one server error number.
func reported(number uint16, message string) error {
	return &lib.MySQLError{Number: number, Message: message}
}

func TestTheTwoKeyRefusalsAPureCompileCannotPreventAreExplained(t *testing.T) {
	for name, c := range map[string]struct {
		err   error
		says  []string
		plain bool
	}{
		"a text column in a key": {
			err: reported(errBlobKeyWithoutLength,
				"BLOB/TEXT column 'body' used in key specification without a key length"),
			says: []string{"prefix length", "MariaDB indexes", "name columns and not types", "1170"},
		},
		"a key too long": {
			err:  reported(errKeyTooLong, "Specified key was too long; max key length is 3072 bytes"),
			says: []string{"3072", "768", "utf8mb4", "1071"},
		},
		"anything else passes through": {
			err:   reported(1146, "Table 'migr.nope' doesn't exist"),
			plain: true,
		},
		"an error the library did not report": {
			err:   errors.New("connection reset"),
			plain: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := explainExec(c.err)

			if c.plain {
				if !errors.Is(got, c.err) {
					t.Fatalf("explainExec replaced %v with %v", c.err, got)
				}

				if errors.Is(got, ErrIndexKey) {
					t.Errorf("an unrelated failure was reported as a key refusal: %v", got)
				}

				return
			}

			if !errors.Is(got, ErrIndexKey) {
				t.Fatalf("explainExec returned %v, want %v", got, ErrIndexKey)
			}

			if !errors.Is(got, c.err) {
				t.Error("the server's own failure did not survive being explained")
			}

			for _, phrase := range c.says {
				if !strings.Contains(got.Error(), phrase) {
					t.Errorf("the explanation does not mention %q: %v", phrase, got)
				}
			}
		})
	}

	t.Log("Both are about a column's type, and add_index, add_unique and add_primary_key name columns.")
	t.Log("So the server's refusal is what an operator sees and what this adds is the rule -- including")
	t.Log("that MariaDB indexes a longtext without a prefix, so the same migration succeeds there.")
	t.Log("Anything else passes through, because reporting an unrelated failure as a key refusal is how")
	t.Log("an operator learns to ignore the explanation.")
}

func TestTheServersOwnMessageIsKeptRatherThanReplaced(t *testing.T) {
	server := reported(errBlobKeyWithoutLength,
		"BLOB/TEXT column 'body' used in key specification without a key length")

	got := explainExec(server)

	if !strings.Contains(got.Error(), "BLOB/TEXT column 'body'") {
		t.Errorf("the server's own message is gone: %v", got)
	}

	t.Log("An operator searches for the server's wording, so it is carried rather than paraphrased.")
	t.Log("What this driver adds sits beside it.")
}

func TestExpandRefusesAnOperationItNeverAsksForASessionFor(t *testing.T) {
	c := &mysqlConn{}

	_, err := c.Expand(t.Context(), ir.DropTable{Table: "users"})
	if !errors.Is(err, ErrRedefine) {
		t.Fatalf("Expand returned %v, want %v", err, ErrRedefine)
	}

	if !strings.Contains(err.Error(), "drop_table") {
		t.Errorf("the refusal does not name the operation: %v", err)
	}

	t.Log("Only what the declaration calls emulated reaches Expand, so anything else arriving is a")
	t.Log("bug in this driver rather than a migration's problem -- and it says so.")
}

func TestACatalogRowCarryingAnAttributeARedefinitionWouldLoseIsRefused(t *testing.T) {
	op := ir.AlterColumn{Table: "users", Column: "id", Type: typePointer(t, "int64")}

	for name, c := range map[string]struct {
		found existingColumn
		says  string
	}{
		"an ON UPDATE clause on MySQL": {
			found: existingColumn{declared: "datetime(6)", data: "datetime",
				extra: "on update CURRENT_TIMESTAMP(6)"},
			says: "on update",
		},
		"an ON UPDATE clause on MariaDB": {
			found: existingColumn{declared: "datetime(6)", data: "datetime",
				extra: "on update current_timestamp(6)"},
			says: "on update",
		},
		"a virtual generated column": {
			found: existingColumn{declared: "int", data: "int", extra: "VIRTUAL GENERATED"},
			says:  "VIRTUAL GENERATED",
		},
		"a stored generated column": {
			found: existingColumn{declared: "int", data: "int", extra: "STORED GENERATED"},
			says:  "STORED GENERATED",
		},
		"a collation this driver did not set": {
			found: existingColumn{declared: "varchar(10)", data: "varchar",
				collation: "utf8mb4_general_ci"},
			says: "utf8mb4_general_ci",
		},
		"an EXTRA this build has never seen": {
			found: existingColumn{declared: "int", data: "int", extra: "SOMETHING NEW"},
			says:  "SOMETHING NEW",
		},
	} {
		t.Run(name, func(t *testing.T) {
			err := checkRestatableColumn(op.Table, op.Column, c.found)

			if !errors.Is(err, ErrRedefine) {
				t.Fatalf("the column was accepted, or refused with %v", err)
			}

			if !strings.Contains(err.Error(), c.says) {
				t.Errorf("the refusal does not mention %q: %v", c.says, err)
			}

			if !strings.Contains(err.Error(), "users.id") {
				t.Errorf("the refusal does not name the column: %v", err)
			}
		})
	}

	t.Log("The last case is the whole shape of this check: it fails closed. EXTRA is empty for an")
	t.Log("ordinary column and carries every attribute a redefinition would drop, so anything in it")
	t.Log("this build cannot name is refused rather than silently discarded. DEFAULT_GENERATED is the")
	t.Log("one value stripped first, because it describes the default and the default is handled apart.")
	t.Log("")
	t.Log("EXTRA is the only field consulted, and the mutation sweep is why. A separate check on")
	t.Log("GENERATION_EXPRESSION survived every test: both servers set EXTRA to VIRTUAL GENERATED or")
	t.Log("STORED GENERATED for the same column, so it was a second producer of an answer this one")
	t.Log("already gives -- the finding M8-T6 and M9-T1 each reached by deleting one.")
}

func TestAColumnThisDriverCouldHaveCreatedIsRestatedRatherThanRefused(t *testing.T) {
	op := ir.AlterColumn{Table: "users", Column: "email", Type: typePointer(t, "string(512)")}

	for name, found := range map[string]existingColumn{
		"a collated column carrying this driver's own collation": {
			declared: "varchar(255)", data: "varchar", collation: collation,
		},
		"an uncollated column, which records no collation at all": {
			declared: "int", data: "int",
		},
		"a column whose only EXTRA describes its expression default": {
			declared: "longtext", data: "longtext", collation: collation,
		},
	} {
		t.Run(name, func(t *testing.T) {
			if err := checkRestatableColumn(op.Table, op.Column, found); err != nil {
				t.Errorf("a restatable column was refused: %v", err)
			}
		})
	}
}

func TestASelfNumberingColumnKeepsItsAutoIncrementAcrossAnIntegerTypeChange(t *testing.T) {
	found := existingColumn{declared: "int", data: "int", autoIncrement: true}
	op := ir.AlterColumn{Table: "tickets", Column: "id", Type: typePointer(t, "int64")}

	if err := checkRestatableColumn(op.Table, op.Column, found); err != nil {
		t.Fatalf("a self-numbering column was refused before restating: %v", err)
	}

	restated, err := restate(op, found)
	if err != nil {
		t.Fatalf("restate refused a kept counter: %v", err)
	}

	got := restated.render()

	want := "ALTER TABLE `tickets` MODIFY COLUMN `id` bigint NOT NULL AUTO_INCREMENT"
	if got != want {
		t.Errorf("restated\n%s\nwant\n%s", got, want)
	}

	t.Log("The redefinition MySQL spells a column change as drops every attribute it does not restate,")
	t.Log("so AUTO_INCREMENT -- and the table's counter with it -- is restated here or lost.")
}

func TestAnAlterationThatCouldNotKeepTheCounterIsRefused(t *testing.T) {
	found := existingColumn{declared: "int", data: "int", autoIncrement: true}

	for name, op := range map[string]ir.AlterColumn{
		"a change to a non-integer type": {Table: "t", Column: "id",
			Type: typePointer(t, "string(32)")},
		"making it nullable":  {Table: "t", Column: "id", Nullable: boolPointer(true)},
		"giving it a default": {Table: "t", Column: "id", Default: ir.Literal("1")},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := restate(op, found); !errors.Is(err, ErrRedefine) {
				t.Fatalf("the alteration was accepted, or refused with %v", err)
			}
		})
	}

	t.Log("MySQL keeps the counter only across a change that leaves the column an integer it can number:")
	t.Log("a NOT NULL one with no default. Anything else would drop it, so the driver refuses first.")
}

func TestTheAutoIncrementMarkerIsReadOutOfExtraOnItsOwn(t *testing.T) {
	for extra, auto := range map[string]bool{
		"auto_increment":                 true,
		"AUTO_INCREMENT":                 true,
		"":                               false,
		"on update CURRENT_TIMESTAMP(6)": false,
	} {
		if carriesAutoIncrement(extra) != auto {
			t.Errorf("carriesAutoIncrement(%q) = %v, want %v", extra, !auto, auto)
		}
	}

	if got := beyondAutoIncrement("auto_increment"); got != "" {
		t.Errorf("beyondAutoIncrement left %q, want empty", got)
	}

	if got := beyondAutoIncrement("on update CURRENT_TIMESTAMP(6)"); got != "on update CURRENT_TIMESTAMP(6)" {
		t.Errorf("beyondAutoIncrement dropped a real attribute: %q", got)
	}

	t.Log("The marker is lifted into its own field so a plain self-numbering column is restatable, where")
	t.Log("a genuinely unrestatable attribute left in EXTRA still fails the redefinition closed.")
}

func TestIdentityIsReadBackFromTheAutoIncrementMarker(t *testing.T) {
	integer := exactColumnType(t, "int64", "bigint")
	floating := exactColumnType(t, "float64", "float")

	for name, c := range map[string]struct {
		extra string
		typ   schema.ColumnType
		want  ir.Identity
		mark  bool
	}{
		"an integer auto column": {extra: "auto_increment", typ: integer, want: ir.IdentityByDefault},
		"an upper-cased marker":  {extra: "AUTO_INCREMENT", typ: integer, want: ir.IdentityByDefault},
		"a float auto column":    {extra: "auto_increment", typ: floating, mark: true},
		"a plain column":         {extra: "", typ: integer},
		"an on-update column":    {extra: "on update CURRENT_TIMESTAMP(6)", typ: integer},
	} {
		t.Run(name, func(t *testing.T) {
			got, mark := identityOf(c.extra, c.typ)

			if got != c.want {
				t.Errorf("identityOf read %q, want %q", got, c.want)
			}

			if mark != c.mark {
				t.Errorf("identityOf marked %v, want %v", mark, c.mark)
			}
		})
	}

	t.Log("Neither MySQL nor MariaDB enforces ALWAYS, so an integer AUTO_INCREMENT column reads back BY")
	t.Log("DEFAULT. A float, double or decimal one MySQL also numbers has no identity the IR carries, so")
	t.Log("it is marked unrepresentable instead of read as an identity the differ could not rebuild.")
}

// exactColumnType builds a column type that names a logical type exactly, as the catalog read would.
func exactColumnType(t *testing.T, spelling, native string) schema.ColumnType {
	t.Helper()

	typed, err := schema.ExactType(*typePointer(t, spelling), native)
	if err != nil {
		t.Fatalf("building a column type for %q: %v", spelling, err)
	}

	return typed
}

func TestDefaultGeneratedIsStrippedSoItIsNotMistakenForAnAttribute(t *testing.T) {
	for extra, want := range map[string]string{
		"DEFAULT_GENERATED": "",
		"DEFAULT_GENERATED on update CURRENT_TIMESTAMP(6)": "on update CURRENT_TIMESTAMP(6)",
		"auto_increment": "auto_increment",
		"":               "",
	} {
		got := unrestatableExtra(extra)
		if got != want {
			t.Errorf("stripping %q left %q, want %q", extra, got, want)
		}
	}

	t.Log("MySQL sets EXTRA to DEFAULT_GENERATED for any column with an expression default, so a check")
	t.Log("that refused a non-empty EXTRA outright would refuse every column this driver gave one to.")
	t.Log("The same reasoning as the history store's GENERATION_EXPRESSION filter, one field over.")
}

func TestWhetherAColumnCarriesADefaultIsReadPerVariant(t *testing.T) {
	recorded := func(v string) *string { return &v }

	for name, c := range map[string]struct {
		variant  Variant
		recorded *string
		want     bool
	}{
		"nothing recorded, MySQL":        {variant: MySQL, want: false},
		"nothing recorded, MariaDB":      {variant: MariaDB, want: false},
		"MariaDB's unquoted NULL":        {variant: MariaDB, recorded: recorded("NULL"), want: false},
		"MySQL's unquoted NULL is real":  {variant: MySQL, recorded: recorded("NULL"), want: true},
		"MariaDB's quoted NULL is real":  {variant: MariaDB, recorded: recorded("'NULL'"), want: true},
		"a value, MySQL":                 {variant: MySQL, recorded: recorded("it's"), want: true},
		"a value, MariaDB":               {variant: MariaDB, recorded: recorded("'it''s'"), want: true},
		"an expression default, MySQL":   {variant: MySQL, recorded: recorded(`_utf8mb4\'x\'`), want: true},
		"an expression default, MariaDB": {variant: MariaDB, recorded: recorded("'x'"), want: true},
	} {
		t.Run(name, func(t *testing.T) {
			session := &mysqlConn{version: serverVersion{variant: c.variant}}

			if got := session.carriesDefault(c.recorded); got != c.want {
				t.Errorf("carriesDefault is %v, want %v", got, c.want)
			}
		})
	}

	t.Log("The two middle cases are why this is variant-shaped rather than one rule. DEFAULT NULL on a")
	t.Log("nullable column means the same as no default; MySQL records it as SQL null and MariaDB as")
	t.Log("the four characters NULL. On MySQL those same four characters are a column whose default is")
	t.Log("the string NULL, which is a real default. Measured on both, and anything unrecognized counts")
	t.Log("as present -- which refuses rather than drops.")
}

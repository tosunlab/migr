package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/capability"
	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/rule"
	"github.com/tosunlab/migr/internal/validate"
)

// reviewedPlan is a plan holding everything a pull-request comment can show about one.
func reviewedPlan() compiledPlan {
	return compiledPlan{
		Database: "default", Direction: ir.Up, Recorded: true, Batch: 4, Statements: 5, Direct: 1, Chunked: 1,
		Ceiling: capability.BriefExclusive, safety: true,
		Migrations: []compiledMigration{
			{
				Ordinal: 1, Version: "20261101T090000", File: "20261101T090000_add_orders.go",
				Operations: []operation{
					{Index: 1, Kind: ir.KindCreateTable, Support: capability.SupportNative, Lock: capability.LockFree,
						NewTable: true, Statements: []string{"CREATE TABLE \"orders\" (\"id\" bigint NOT NULL)"}},
					{Index: 2, Kind: ir.KindAddIndex, Support: capability.SupportNative, Lock: capability.LockFree,
						Declared: capability.LongExclusive, NoTransaction: []int{1},
						Rewrite: &rewriteDoc{Name: driver.RewriteConcurrentIndex, Reason: "builds without blocking writes",
							Plain: 1},
						Statements: []string{"CREATE INDEX CONCURRENTLY \"orders_note\" ON \"users\" (\"note\")"}},
					{Index: 3, Kind: ir.KindAlterColumn, Support: capability.SupportNative,
						Lock: capability.TableRewrite, RewritesTable: true, OverCeiling: true, Destroys: "users.note",
						Refused: true, Statements: []string{"ALTER TABLE \"users\" ALTER COLUMN \"note\" TYPE text"}},
					{Index: 4, Kind: ir.KindAddForeignKey, Support: capability.SupportEmulated,
						Strategy: "table rebuild", Lock: capability.BriefExclusive, Deferred: true},
				},
			},
			{
				Ordinal: 2, Version: "20261101T090100", File: "20261101T090100_tidy_notes.sql",
				Direct: []direct{{SQL: "SELECT count(*) FROM users", Args: []string{"1"}}},
				Operations: []operation{
					{Index: 1, Kind: ir.KindRaw, Support: capability.SupportNative, Lock: capability.LockUnknown,
						OverCeiling: true, Statements: []string{"UPDATE users SET note = 'a | b ``` c'"}},
					{Index: 2, Kind: ir.KindDataBackfill, Support: capability.SupportNative,
						Lock: capability.LockFree, Declared: capability.TableRewrite, Rows: "where note IS NULL",
						Chunks: &chunks{Table: "users", Key: []string{"id"}, Rows: 1000, Pause: "50ms"}},
					{Index: 3, Kind: ir.KindDropView, Support: capability.SupportUnsupported,
						Reason: "this server keeps no views", Lock: capability.BriefExclusive},
				},
			},
		},
		InvalidIndexes: []invalidIndex{{Table: "users", Index: "users_email",
			Definition: "CREATE INDEX users_email ON users (email)"}},
	}
}

// reviewedValidation is a validation run holding a problem, a warning and a half nothing could judge.
func reviewedValidation() validation {
	return validation{
		Database: "default", Driver: "postgres", Connected: true, Server: "PostgreSQL 17.2", Language: "go",
		Checked: 3,
		Problems: []fault{{Version: "20261101T090000", File: "20261101T090000_add_orders.go",
			Check: validate.CheckReverse, Direction: ir.Down, Operation: 2, Kind: ir.KindDropColumn,
			Detail: "nothing records what the column held | so its undo cannot restore it"}},
		Warnings: []fault{{Version: "20261101T090100", File: "20261101T090100_tidy_notes.sql",
			Check: validate.CheckLint, Rule: rule.NotNullWithoutDefault, Direction: ir.Up, Operation: 1,
			Kind: ir.KindAddColumn, Detail: "a NOT NULL column with no default fails on a table holding rows"}},
		Unchecked: []unchecked{{Version: "20261101T090200", File: "20261101T090200_seed.ts", Direction: ir.Up,
			Reason: "the runtime did not answer"}},
	}
}

func TestAPlanRendersAsTheMarkdownAPullRequestCommentShows(t *testing.T) {
	compareMarkdown(t, "plan.md", reviewedPlan().Markdown())
}

func TestAValidationRendersAsTheMarkdownAPullRequestCommentShows(t *testing.T) {
	compareMarkdown(t, "validate.md", reviewedValidation().Markdown())
}

// compareMarkdown holds one rendering to its golden file in testdata, or rewrites it under -update.
func compareMarkdown(t *testing.T, name, got string) {
	t.Helper()

	path := filepath.Join("testdata", name)

	if *update {
		if err := os.WriteFile(path, []byte(got), 0o600); err != nil {
			t.Fatalf("writing %s: %v", path, err)
		}

		return
	}

	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s (make golden-update writes it): %v", path, err)
	}

	if got != string(want) {
		t.Errorf("the Markdown renders differently from %s; read the difference, then make golden-update", path)
		t.Log(lineDifference(string(want), got))
	}
}

func TestATableCellHoldsWhateverTheSQLSays(t *testing.T) {
	cases := map[string]string{
		"a | b":       "a \\| b",
		"one\ntwo":    "one<br>two",
		"plain":       "plain",
		"`quoted`":    "`` `quoted` ``",
		"run ``` end": "````run ``` end````",
	}

	for text, want := range cases {
		got := cell(text)
		if strings.Contains(text, "`") {
			got = code(text)
		}

		if got != want {
			t.Errorf("rendering %q gave %q, want %q", text, got, want)
		}
	}

	if fence := fenced("sql", "SELECT '```'"); !strings.HasPrefix(fence, "````sql\n") {
		t.Errorf("a block holding three backticks is fenced as %q, which it would close early", fence)
	}
}

func TestPlanWritesMarkdownWhenAsked(t *testing.T) {
	dir, _, drivers := staged(t)

	out, _, err := runWith(t, dir, noon, drivers, "plan", "--safety", "--format", "markdown")
	if err != nil {
		t.Fatalf("migr plan --format markdown: %v", err)
	}

	if !strings.HasPrefix(out, "### migr plan: `default`, up") || !strings.Contains(out, "| # | Operation |") {
		t.Errorf("migr plan --format markdown wrote:\n%s", out)
	}

	out, _, err = runWith(t, dir, noon, drivers, "validate", "--format", "markdown")
	if err != nil {
		t.Fatalf("migr validate --format markdown: %v", err)
	}

	if !strings.HasPrefix(out, "### migr validate: `default`") {
		t.Errorf("migr validate --format markdown wrote:\n%s", out)
	}
}

// compile-time proof that both results render for a pull request.
var _ = []markdowner{compiledPlan{}, validation{}}

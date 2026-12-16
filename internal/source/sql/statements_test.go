package sql

import (
	"slices"
	"testing"

	"github.com/tosunlab/migr/internal/driver"
)

// The dialects the drivers declare, spelled out here because a core package may not import a driver.
var (
	mysqlDialect    = driver.Lexicon{HashComments: true, Backticks: true}
	postgresDialect = driver.Lexicon{EscapeStrings: true, DollarQuotes: true}
	sqliteDialect   = driver.Lexicon{Backticks: true}
)

func TestEachDialectSplitsOnlyWhereItsOwnQuotingAndCommentsEnd(t *testing.T) {
	tests := []struct {
		name    string
		lex     driver.Lexicon
		section string
		want    []string
	}{
		{name: "mysql: a backslash is literal under NO_BACKSLASH_ESCAPES", lex: mysqlDialect,
			section: "INSERT INTO t VALUES ('C:\\');\nSELECT 1;",
			want:    []string{"INSERT INTO t VALUES ('C:\\');", "SELECT 1;"}},
		{name: "mysql: a doubled quote in a double-quoted string", lex: mysqlDialect,
			section: "SELECT \"say \"\"hi; there\"\"\";\nSELECT 1;",
			want:    []string{"SELECT \"say \"\"hi; there\"\"\";", "SELECT 1;"}},
		{name: "mysql: a # comment holding a quote", lex: mysqlDialect,
			section: "# don't split here\nSELECT 1;\nSELECT 2;",
			want:    []string{"# don't split here\nSELECT 1;", "SELECT 2;"}},
		{name: "mysql: a # comment holding a semicolon", lex: mysqlDialect,
			section: "SELECT 1; # a; b\nSELECT 2;",
			want:    []string{"SELECT 1;", "# a; b\nSELECT 2;"}},
		{name: "mysql: a backtick identifier holding a semicolon", lex: mysqlDialect,
			section: "CREATE TABLE `a;b` (id int);\nSELECT 1;",
			want:    []string{"CREATE TABLE `a;b` (id int);", "SELECT 1;"}},
		{name: "mysql: a doubled backtick", lex: mysqlDialect,
			section: "CREATE TABLE `a``;b` (id int);\nSELECT 1;",
			want:    []string{"CREATE TABLE `a``;b` (id int);", "SELECT 1;"}},
		{name: "mysql: dollars inside a name are no quote", lex: mysqlDialect,
			section: "CREATE TABLE price$usd$ (id int);\nSELECT 1;",
			want:    []string{"CREATE TABLE price$usd$ (id int);", "SELECT 1;"}},
		{name: "postgres: an E string's escaped quote", lex: postgresDialect,
			section: "INSERT INTO t VALUES (E'it\\'s; fine');\nSELECT 1;",
			want:    []string{"INSERT INTO t VALUES (E'it\\'s; fine');", "SELECT 1;"}},
		{name: "postgres: a lowercase e string", lex: postgresDialect,
			section: "SELECT e'a\\';b';\nSELECT 1;",
			want:    []string{"SELECT e'a\\';b';", "SELECT 1;"}},
		{name: "postgres: a backslash is literal in a standard string", lex: postgresDialect,
			section: "INSERT INTO t VALUES ('C:\\');\nSELECT 1;",
			want:    []string{"INSERT INTO t VALUES ('C:\\');", "SELECT 1;"}},
		{name: "postgres: an e ending a word opens no E string", lex: postgresDialect,
			section: "SELECT some_type'x\\';\nSELECT 1;",
			want:    []string{"SELECT some_type'x\\';", "SELECT 1;"}},
		{name: "postgres: # is an operator", lex: postgresDialect,
			section: "SELECT 5 # 3;\nSELECT 'x';",
			want:    []string{"SELECT 5 # 3;", "SELECT 'x';"}},
		{name: "postgres: dollars inside a name are no quote", lex: postgresDialect,
			section: "SELECT a$b$ FROM t;\nSELECT 1;",
			want:    []string{"SELECT a$b$ FROM t;", "SELECT 1;"}},
		{name: "postgres: a dollar-quoted body", lex: postgresDialect,
			section: "CREATE FUNCTION f() RETURNS int AS $$ SELECT 1; $$ LANGUAGE sql;\nSELECT 2;",
			want:    []string{"CREATE FUNCTION f() RETURNS int AS $$ SELECT 1; $$ LANGUAGE sql;", "SELECT 2;"}},
		{name: "sqlite: a backtick identifier holding a semicolon", lex: sqliteDialect,
			section: "CREATE TABLE `a;b` (id int);\nSELECT 1;",
			want:    []string{"CREATE TABLE `a;b` (id int);", "SELECT 1;"}},
		{name: "sqlite: a backslash is literal", lex: sqliteDialect,
			section: "INSERT INTO t VALUES ('C:\\');\nSELECT 1;",
			want:    []string{"INSERT INTO t VALUES ('C:\\');", "SELECT 1;"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Statements(tt.section, tt.lex); !slices.Equal(got, tt.want) {
				t.Errorf("Statements() = %q, want %q", got, tt.want)
			}
		})
	}

	t.Log("A merged statement runs two statements as one raw operation, so a failure in either")
	t.Log("records the wrong position and -- migr:no-transaction scopes the wrong statement; a split")
	t.Log("inside a string sends the server half a statement.")
}

func TestStatementsSplitsOnTheSemicolonsNothingHides(t *testing.T) {
	tests := []struct {
		name    string
		section string
		want    []string
	}{
		{
			name:    "nothing at all",
			section: "",
		},
		{
			name:    "whitespace only",
			section: "\n\n   \t\n",
		},
		{
			name:    "comments only",
			section: "-- write the undo here\n/* and here */\n",
		},
		{
			name:    "one statement with no terminator",
			section: "CREATE TABLE users (id bigint)",
			want:    []string{"CREATE TABLE users (id bigint)"},
		},
		{
			name:    "one statement with a terminator",
			section: "CREATE TABLE users (id bigint);\n",
			want:    []string{"CREATE TABLE users (id bigint);"},
		},
		{
			name:    "two statements",
			section: "CREATE TABLE users (id bigint);\nCREATE INDEX i ON users (id);\n",
			want: []string{
				"CREATE TABLE users (id bigint);",
				"CREATE INDEX i ON users (id);",
			},
		},
		{
			name:    "a trailing semicolon adds no empty statement",
			section: "DROP TABLE users;;\n;\n",
			want:    []string{"DROP TABLE users;"},
		},
		{
			name:    "a leading comment belongs to the statement it introduces",
			section: "-- the users table\nCREATE TABLE users (id bigint);\n",
			want:    []string{"-- the users table\nCREATE TABLE users (id bigint);"},
		},
		{
			name:    "a semicolon inside a line comment",
			section: "CREATE TABLE users (id bigint) -- a; b\n;\n",
			want:    []string{"CREATE TABLE users (id bigint) -- a; b\n;"},
		},
		{
			name:    "a semicolon inside a block comment",
			section: "CREATE TABLE users (/* a; b */ id bigint);",
			want:    []string{"CREATE TABLE users (/* a; b */ id bigint);"},
		},
		{
			name:    "a block comment that nests, as PostgreSQL allows",
			section: "SELECT 1 /* outer /* inner; */ still; */;",
			want:    []string{"SELECT 1 /* outer /* inner; */ still; */;"},
		},
		{
			name:    "a semicolon inside a string",
			section: "INSERT INTO t VALUES ('a;b');",
			want:    []string{"INSERT INTO t VALUES ('a;b');"},
		},
		{
			name:    "a doubled quote inside a string",
			section: "INSERT INTO t VALUES ('it''s; fine');\nSELECT 1;",
			want: []string{
				"INSERT INTO t VALUES ('it''s; fine');",
				"SELECT 1;",
			},
		},
		{
			name:    "a semicolon inside a quoted identifier",
			section: `ALTER TABLE "odd;name" ADD COLUMN a int;`,
			want:    []string{`ALTER TABLE "odd;name" ADD COLUMN a int;`},
		},
		{
			name:    "a dollar-quoted body",
			section: "CREATE FUNCTION f() RETURNS int AS $$ BEGIN RETURN 1; END; $$ LANGUAGE plpgsql;",
			want: []string{
				"CREATE FUNCTION f() RETURNS int AS $$ BEGIN RETURN 1; END; $$ LANGUAGE plpgsql;",
			},
		},
		{
			name:    "a tagged dollar-quoted body",
			section: "CREATE FUNCTION f() RETURNS int AS $body$ SELECT 1; $body$ LANGUAGE sql;\nSELECT 2;",
			want: []string{
				"CREATE FUNCTION f() RETURNS int AS $body$ SELECT 1; $body$ LANGUAGE sql;",
				"SELECT 2;",
			},
		},
		{
			name:    "adjacent placeholders are not a dollar quote",
			section: "SELECT $1$2 FROM t;\nSELECT 2;",
			want: []string{
				"SELECT $1$2 FROM t;",
				"SELECT 2;",
			},
		},
		{
			name:    "an empty string literal",
			section: "INSERT INTO t VALUES ('');\nSELECT 2;",
			want: []string{
				"INSERT INTO t VALUES ('');",
				"SELECT 2;",
			},
		},
		{
			name:    "a placeholder is not a dollar quote",
			section: "INSERT INTO t VALUES ($1);\nSELECT 2;",
			want: []string{
				"INSERT INTO t VALUES ($1);",
				"SELECT 2;",
			},
		},
		{
			name:    "an unterminated string swallows the rest rather than splitting it",
			section: "INSERT INTO t VALUES ('unclosed; SELECT 1;",
			want:    []string{"INSERT INTO t VALUES ('unclosed; SELECT 1;"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Statements(tt.section, driver.StandardLexicon); !slices.Equal(got, tt.want) {
				t.Errorf("Statements() = %q, want %q", got, tt.want)
			}
		})
	}

	t.Log("Splitting is a lexical property of the file, not of the engine. The one case that")
	t.Log("would cost data rather than tidiness is the dollar-quoted body: cut at the first")
	t.Log("semicolon inside it, a PL/pgSQL function becomes two statements that are both invalid.")
}

func TestACommentOnlyChunkIsNotAStatement(t *testing.T) {
	got := Statements("SELECT 1;\n-- nothing follows this\n", driver.StandardLexicon)

	if len(got) != 1 {
		t.Errorf("Statements() = %q, want only the statement that runs", got)
		t.Log("A trailing comment compiled to a raw operation would be a statement migr counts,")
		t.Log("records a position for, and offers to resume from, having changed nothing.")
	}
}

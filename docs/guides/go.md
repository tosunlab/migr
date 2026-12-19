---
title: Go
---

# Writing migrations in Go

A Go migration is a type with an `Up` method that describes the change through a schema builder.
migr compiles what it describes for whichever database it runs against, and derives the down from it
unless you write one.

## Set up

Migrations live in a package of their own inside your module, and the SDK is a separate module, so
it brings no database driver into your application:

```console
$ go get github.com/tosunlab/migr/sdk/go
```

```yaml
# migr.yaml, beside go.mod or anywhere inside the module
version: 1
migrations:
  dir: ./migrations
  language: go
databases:
  default:
    driver: postgres
    dsn: ${DATABASE_URL}
```

```console
$ migr create create_accounts
created migrations/20261023T120000_create_accounts.go
```

The template explains itself. A migration registers itself from `init`, and its version comes from
its file name:

```go
package migrations

import (
	"context"

	migr "github.com/tosunlab/migr/sdk/go"
)

func init() { migr.Register(CreateAccounts{}) }

// CreateAccounts adds the accounts table.
type CreateAccounts struct{}

// Up creates the table with its key inline.
func (CreateAccounts) Up(ctx context.Context, s *migr.Schema) error {
	return s.CreateTable("accounts").
		Column("id", migr.Int64()).
		Column("email", migr.String(255)).
		Column("created_at", migr.TimestampTZ()).Default(migr.Call(migr.FuncCurrentTimestamp)).
		PrimaryKey("id").
		Apply(ctx)
}
```

**How migr runs it:** it generates a small runner in `.migr/go/`, builds it with your Go toolchain,
and speaks to it over a pipe. The build is cached by content. The machine running `migr` therefore
needs Go, and the `.migr/` directory ignores itself, so it never shows up in version control.

## Describing a change

- **`s.CreateTable(name)`** builds a new table, with its primary key stated inline.
- **`s.Table(name)`** changes one that exists. Its chain adds, drops, renames and alters columns,
  indexes, unique constraints, checks, foreign keys and the primary key.
- **`s.View(name)`** creates, replaces or drops a view.

Two conventions are built into the API, so getting them wrong isn't possible:
- **a column is `NOT NULL` unless the chain says `Null()`;**
- **nothing is emitted until `Apply`.** A chain built without it fails the migration, so a migration
  can't report a change it never made.

Types are logical, and each driver maps them to native ones: `String(n)`, `Text()`, `Bool()`,
`Int16()`, `Int32()`, `Int64()`, `Float32()`, `Float64()`, `Decimal(p, s)`, `UUID()`, `JSON()`,
`Timestamp()`, `TimestampTZ()`, `Date()`, `Time()`, `Binary()`, `Enum(values...)` and `Array(of)`.

```go
func (AddNickname) Up(ctx context.Context, s *migr.Schema) error {
	return s.Table("accounts").
		AddColumn("nickname", migr.String(64)).Null().
		AddIndex("idx_accounts_nickname", "nickname").
		Apply(ctx)
}
```

## Indexes, comments and generated columns

An index can cover some rows only, can be keyed on expressions, and can be unique. The predicate
and each expression are your database's own SQL, embedded as written:

```go
func (IndexAccounts) Up(ctx context.Context, s *migr.Schema) error {
	return s.Table("accounts").
		AddIndex("uq_accounts_live_email", "email").Where("deleted_at IS NULL").Unique().
		AddIndexOn("idx_accounts_email_lower", migr.Key("tenant_id"), migr.Expr("lower(email)")).
		CommentColumn("email", "where receipts go").
		Apply(ctx)
}
```

A unique key over plain columns that covers every row is `AddUnique`, so `Unique()` needs a `Where`
or an expression key. A new table or column takes its comment inline with `Commented("…")`. MySQL
and MariaDB have no partial indexes, MariaDB has no expression keys, and SQLite stores no
comments; each refuses the operation with the reason rather than building less than you asked for.
`DropIndex(...).Was(...)` takes `migr.Columns(...)` for a plain index or a `migr.IndexDef` for one
with a predicate, keys or uniqueness.

A generated column is computed by the database from the rest of the row, either kept with it
(`GeneratedStored`) or computed on every read (`GeneratedVirtual`):

```go
func (AddEmailDomain) Up(ctx context.Context, s *migr.Schema) error {
	return s.Table("accounts").
		AddColumn("email_domain", migr.String(255)).Null().GeneratedStored("lower(split_part(email, '@', 2))").
		Apply(ctx)
}
```

It takes no default, and no migration can write into it or alter it in place: change one by dropping
it and adding it back. PostgreSQL 16 and 17 have no virtual generated columns, and adding a stored one
rewrites the table on PostgreSQL, MySQL and SQLite, which its lock verdict says.

## Identity columns

An identity column numbers itself from a counter the database keeps. `Identity()` keeps a value an
insert gives and assigns one it omits; `IdentityAlways()` assigns every value and refuses one an
insert gives. It numbers an `Int16`, `Int32` or `Int64` column only, always holds a value, and takes
no default:

```go
func (CreateTickets) Up(ctx context.Context, s *migr.Schema) error {
	return s.CreateTable("tickets").
		Column("id", migr.Int64()).Identity().
		Column("title", migr.String(255)).
		PrimaryKey("id").
		Apply(ctx)
}
```

Only PostgreSQL accepts `IdentityAlways()`; MySQL, MariaDB and SQLite refuse it with the reason.
MySQL and MariaDB need the identity column to lead the primary key, and SQLite needs it to be an int64 that is the
table's sole primary-key column. Adding an identity column to an existing table works on PostgreSQL
only.

## Sequences

A stand-alone sequence is a named counter your application draws numbers from, such as invoice
numbers:

```go
func (CountInvoices) Up(ctx context.Context, s *migr.Schema) error {
	return s.Sequence("invoice_numbers").
		Create(migr.SequenceDef{Start: migr.Count(1000), Cache: migr.Count(20)}).
		Apply(ctx)
}

func (StepInvoices) Up(ctx context.Context, s *migr.Schema) error {
	return s.Sequence("invoice_numbers").
		Alter(migr.SequenceDef{Start: migr.Count(1000), Increment: migr.Count(10), Cache: migr.Count(20)}).
		Was(migr.SequenceDef{Start: migr.Count(1000), Cache: migr.Count(20)}).
		Apply(ctx)
}
```

An attribute you leave out takes migr's own default, the same on every database: it counts up by 1
from 1, caches 1 value, and fails rather than wrapping past its last value. `Alter` states the
whole new definition rather than a change to it, and never moves the value the sequence has
reached. `Drop().Was(...)` records the definition so the drop can be undone, which starts the
counter over. PostgreSQL and MariaDB hold sequences; MySQL and SQLite have none and refuse all three
operations with the reason.

## Extensions

An extension is a package of types and functions the database ships, such as PostgreSQL's
`pgcrypto` or `hstore`:

```go
func (InstallCrypto) Up(ctx context.Context, s *migr.Schema) error {
	if err := s.Extension("pgcrypto").Create().Apply(ctx); err != nil {
		return err
	}

	return s.Extension("hstore").CreateVersion("1.4").Apply(ctx)
}

func (RetireHstore) Up(ctx context.Context, s *migr.Schema) error {
	return s.Extension("hstore").Drop().Was("1.4").Apply(ctx)
}
```

`Create()` installs the server's default version and accepts whichever version is installed later,
so an upgrade made on the server reads as no change; `CreateVersion` pins one. `Drop().Was(version)`
records the installed version so the drop can be undone at exactly that version, or `WasDefault()`
reinstalls the server's default; a table the extension installed comes back empty. `migr diff` never
changes an installed extension's version. Only PostgreSQL has extensions; MySQL, MariaDB and SQLite
refuse both operations with the reason.

## The down

There are three ways a migration can be undone, and it uses exactly one of them:

- **Derived.** Write no `Down`, and migr inverts what `Up` emitted. `migr validate` warns
  (`missing-down`) because the inverse is computed when the rollback runs, from what `Up` emits then.
- **Authored.** Write a `Down`. A drop records what it removes with `Was`, so the drop can itself be
  reversed:

  ```go
  func (AddNickname) Down(ctx context.Context, s *migr.Schema) error {
  	return s.Table("accounts").
  		DropIndex("idx_accounts_nickname").Was(migr.Columns("nickname")).
  		DropColumn("nickname").Was(migr.Column{Name: "nickname", Type: migr.String(64), Nullable: true}).
  		Apply(ctx)
  }
  ```

- **Declared irreversible.** A rollback halts before its first statement and prints your reason:

  ```go
  func (AddTier) Irreversible() string {
  	return "the tiers written after it ran are not recorded anywhere a rollback could restore them from"
  }
  ```

  Writing both `Down` and `Irreversible` is a registration error.

## Asking the database

A migration can read the database and decide what to emit from the answer:

```go
func (AddTier) Up(ctx context.Context, s *migr.Schema) error {
	rows, err := s.Query(ctx, "SELECT count(*) FROM accounts")
	if err != nil {
		return err
	}

	tier := s.Table("accounts").AddColumn("tier", migr.String(16))
	if *rows.Values[0][0] != "0" {
		tier = tier.Default(migr.Literal("free"))
	}

	return tier.Apply(ctx)
}
```

- **Every value is the server's own text**, or `nil` for a null.
- **A read runs against the database as it is now.** So `migr plan` over a queue where an earlier
  pending migration creates the table fails on the read. Apply up to that point first
  (`migr up --to <version>`).
- **The placeholder is the engine's own:** `$1` on PostgreSQL, `?` on MySQL and SQLite.
  `s.Info(ctx)` says which driver this is.
- **A read makes the plan depend on the data.** A preview and the run that follows it can take
  different branches if the data changed between them.

`s.Exec(ctx, sql)` sends a statement the builder can't express. It's the last resort:
- it runs **outside the migration's transaction**, so a later failure doesn't undo it;
- `migr plan` **records it instead of running it**;
- a migration that calls it must write its down, since a statement has no inverse to derive.

## Data migrations

`Table.Backfill`, `Table.CopyInto` and `Table.Transform` write rows. A migration holding nothing
else runs them **in chunks** of `safety.chunk_rows`, each committed on its own, and a stopped run
carries on from its last chunk. A migration that also changes the schema runs them as single
statements inside its transaction.

To change a column's type with no downtime, declare the change once and register one phase per file.
Each phase is its own migration, applied a deploy apart:

```go
func init() {
	migr.Register(migr.ReplaceColumn("users", "email", migr.String(255)).
		With(migr.String(320)).Expand())
}
```

The phases are `Expand`, `Backfill`, `Swap` and `Contract`. The
[zero-downtime guide](../zero-downtime.md#6-changing-a-column-across-deploys) explains the deploy
sequence and `--release`.

## Large tables

A migration implementing `Online` is performed through a shadow copy of its table, kept current from
the server's replication log and swapped in once you confirm it with `migr cutover`:

```go
func (IndexPeople) Online() migr.Strategy { return migr.ShadowTable }
```

The [driver pages](../drivers/postgres.md#shadow-tables) list what each server needs, and the
[zero-downtime guide](../zero-downtime.md#4-shadow-table-migrations) covers the whole workflow.

## Testing

`github.com/tosunlab/migr/sdk/go/migrtest` has three helpers:
- **`Up` and `Down`** capture what a half emits;
- **`Reversal`** reports how a migration is undone;
- **`New`** builds a throwaway project and drives the real `migr` binary against it.

**Tests go in a package of their own, not in the migrations directory.** Discovery accepts only
migrations there, so a `migrations_test.go` beside them fails every command:

```go
package migrationtest

import (
	"slices"
	"testing"

	migr "github.com/tosunlab/migr/sdk/go"
	"github.com/tosunlab/migr/sdk/go/migrtest"

	"example.com/app/migrations"
)

func TestAddNicknameAddsAColumnAndItsIndex(t *testing.T) {
	got := migrtest.Up(t, migrations.AddNickname{}).Kinds()

	if !slices.Equal(got, []migr.Kind{migr.KindAddColumn, migr.KindAddIndex}) {
		t.Errorf("Up emitted %v", got)
	}
}

// stage answers AddTier's one read as a table already holding three accounts.
func stage() migrtest.Stage {
	return migrtest.Stage{Reads: map[string]migr.Rows{
		"SELECT count(*) FROM accounts": migrtest.Answer([]string{"count"}, []string{"3"}),
	}}
}

func TestAddTierDefaultsOnlyWhereAccountsExist(t *testing.T) {
	stage().Up(t, migrations.AddTier{}).Is(t, migr.AddColumn{Table: "accounts", Column: migr.Column{
		Name: "tier", Type: migr.String(16), Default: migr.Literal("free"),
	}})
}

func TestAddTierCannotBeUndone(t *testing.T) {
	if r := stage().Reversal(t, migrations.AddTier{}); r.Undo != migr.UndoDeclared {
		t.Errorf("Undo = %s, want declared", r.Undo)
	}
}
```

A read the stage doesn't answer is refused rather than answered empty, so a test never takes a branch
by accident. `Reversal` runs `Up` too, so it needs the same stage.

## What `migr validate` checks

`migr validate` builds every migration, compiles both directions, and checks that each one can be
undone. It opens no database, so a migration that reads is reported **unchecked** rather than
failed. `migr validate --connect` also asks the target server what it refuses, and checks every
reference a migration makes. `--require-safe` gates each up half on its lock cost. `--dev-url`
runs every migration up and back down in a disposable database, and fails on any error or on a
down that leaves the schema different from what its up found.

## Example projects

[`examples/go-postgres`](../../examples/go-postgres/README.md) is a Go project on PostgreSQL with
the three kinds of down and tests using every `migrtest` helper.
[`examples/zero-downtime`](../../examples/zero-downtime/README.md) replaces a column with
`ReplaceColumn` across five deploys while an app keeps serving.

### migr plan: `default`, up, batch 4

**2 migrations, 7 operations, 5 statements from the operations it could compile, and 1 operation run in chunks.** Nothing was executed and nothing was recorded.

> [!WARNING]
> **2 operations exceed `safety.max_lock_impact` (`brief_exclusive`)**, so `migr plan --require-safe` exits 5 on this plan.

#### 1. `20261101T090000_add_orders.go`

| # | Operation | Runs as | Lock | Notes |
|--:|---|---|---|---|
| 1 | `create_table` | native | `lock_free` (on a table this migration creates) |  |
| 2 | `add_index` | native | `lock_free` (declared long_exclusive, rewritten) | ↳ rewritten (`safety.rewrites.concurrent_index`): 1 statement, each sent differently than declared, builds without blocking writes |
| 3 | `alter_column` | native | **`table_rewrite`** -- rewrites the table | ▲ **over `safety.max_lock_impact` (`brief_exclusive`)**; ? destroys "users.note" |
| 4 | `add_foreign_key` | emulated: table rebuild | `brief_exclusive` | → compiled against the database when it runs |

<details><summary>3 statements</summary>

```sql
-- 1 create_table
CREATE TABLE "orders" ("id" bigint NOT NULL)
-- 2 add_index
-- [no transaction]
CREATE INDEX CONCURRENTLY "orders_note" ON "users" ("note")
-- 3 alter_column
ALTER TABLE "users" ALTER COLUMN "note" TYPE text
```
</details>

#### 2. `20261101T090100_tidy_notes.sql`

| # | Operation | Runs as | Lock | Notes |
|--:|---|---|---|---|
| 1 | `raw` | native | **`unknown`** | ▲ **over `safety.max_lock_impact` (`brief_exclusive`)** |
| 2 | `data_backfill` | native | `lock_free` (declared table_rewrite, one chunk at a time) | rows: where note IS NULL; chunks: 1000 rows at a time by "users" (id), pausing 50ms between them, each committed on its own |
| 3 | `drop_view` | unsupported |  | × this server keeps no views |

```text
!  1 statement this migration runs itself, outside the plan and outside its transaction
   SELECT count(*) FROM users
   -- 1 argument bound
```

<details><summary>1 statement</summary>

````sql
-- 1 raw
UPDATE users SET note = 'a | b ``` c'
````
</details>

<details><summary>Notes</summary>

```text
marked ! above: 1 statement sent through the escape hatch rather than the plan. migr up commits each on its own, before the transaction its migration's operations run in, and a later failure does not undo it.

marked ↳ above: 1 operation this engine performs as a safer sequence than was declared, so the statements shown are what migr up sends. Each runs as declared instead with safety.rewrites.concurrent_index: off, or every one with safety.auto_rewrite: false.

run in chunks above: each chunk is its own transaction, committed with a checkpoint saying how far it got, and the statements shown are one chunk between two keys with every bound argument a placeholder. A run that stops partway leaves the migration dirty, and the next migr up carries on after the last committed chunk.

marked → above: 1 operation this engine compiles against the database immediately before each one runs, so their statements are rendered from the schema the operations ahead of them leave. A preview applies nothing, so only the first operation of the first migration can be compiled exactly, and it is -- migr up expands each of the rest as it reaches it.

marked × above: 1 operation this server declares it cannot perform, with the reason beneath each. migr up refuses the migration they are in before sending anything; this plan prints what it would have sent. The verdict is resolved against the connected server, so another server may answer differently.

marked ? above: 1 operation that nothing has permitted. migr up refuses the migration they are in; this plan reports them. Permit them for one run with --allow-destructive, or for this project by naming their kinds in migr.yaml under validation.allow_destructive.

INVALID indexes -- each is maintained on every write and used by no query, left by a concurrent build or drop that failed:
  !  users_email on users: rebuild it with REINDEX INDEX CONCURRENTLY "users_email", or remove it with DROP INDEX CONCURRENTLY "users_email"
```
</details>

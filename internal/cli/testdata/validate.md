### migr validate: `default` (postgres), 3 migrations

> [!CAUTION]
> **1 problem in 1 migration, 1 warning.**

Every operation was checked against server PostgreSQL 17.2, and 1 check could not be made.

#### Problems

| Migration | Where | Check | Detail |
|---|---|---|---|
| `20261101T090000_add_orders.go` | down operation 2 (drop_column) | `reverse` | nothing records what the column held \| so its undo cannot restore it |

#### Warnings

| Migration | Where | Check | Detail |
|---|---|---|---|
| `20261101T090100_tidy_notes.sql` | up operation 1 (add_column) | `not-null-without-default` | a NOT NULL column with no default fails on a table holding rows |

#### Not checked

| Migration | Half | Operation | Why |
|---|---|---|---|
| `20261101T090200_seed.ts` | up |  | the runtime did not answer |

// The recorded prior state an operation carries in `from`, per docs/ir.md §6.5.
//
// Supplied, the operation inverts exactly; absent, it is irreversible with a reason (§8). Note
// that `from` means two things in this format: a string in rename_table and rename_column, and one
// of these objects everywhere else (§6.6). The two never appear on one operation, so `op` always
// determines which.

import type { Action, Column, Default } from "./column.ts";
import type { Type } from "./type.ts";

/** TableDef is the definition a dropped table had, enough to recreate it. */
export interface TableDef {
  /** Every column the table carried, in order. */
  columns: Column[];
  /** The key columns, omitted when the table had none. */
  primary_key?: string[];
  /** The table's comment, omitted when it had none and never empty. */
  comment?: string;
}

/** ColumnsDef is a bare column list: the definition of a unique constraint or primary key. */
export interface ColumnsDef {
  /** The columns the dropped object covered, in order. */
  columns: string[];
}

/** IndexKey is one part of an index's key: a column, or an expression in the engine's own SQL. */
export interface IndexKey {
  /** The indexed column, set when this part is a column rather than an expression. */
  column?: string;
  /** The engine's own SQL, set when this part is computed rather than a column. */
  expression?: string;
}

/** IndexDef is everything an index is besides its name: its key, the rows it covers, its uniqueness. */
export interface IndexDef {
  /** The indexed columns, in order, for an index keyed by plain columns. */
  columns?: string[];
  /** The key parts, in order, for an index with an expression in its key. */
  keys?: IndexKey[];
  /** The partial-index predicate in the engine's own SQL, omitted to cover every row. */
  where?: string;
  /** Whether the index rejects duplicates, allowed only alongside keys or where. */
  unique?: boolean;
}

/** ForeignKeyDef is the definition a dropped foreign key had. */
export interface ForeignKeyDef {
  /** The referencing side, in order. */
  columns: string[];
  /** The table referred to. */
  references_table: string;
  /** The referenced side, in the same order and of the same width. */
  references_columns: string[];
  /** What happens to a referencing row when its referent is deleted. */
  on_delete?: Action;
  /** What happens to a referencing row when its referent's key changes. */
  on_update?: Action;
}

/** CheckDef is the expression a dropped check constraint carried. */
export interface CheckDef {
  /** The constraint's own SQL, which is engine dialect and does not port. */
  expression: string;
}

/** ViewDef is the query a view was defined by before it was dropped or replaced. */
export interface ViewDef {
  /** The view's own SQL, which is engine dialect and does not port. */
  query: string;
}

/** CommentDef is the comment a set_comment replaced, whose absent text means there was none. */
export interface CommentDef {
  /** The prior comment, absent where there was none. */
  comment?: string;
}

/** ExtensionDef is what an extension is installed at, an absent version meaning the server's default one. */
export interface ExtensionDef {
  /** The installed version, absent when it is the one the server installs by default, never empty or padded. */
  version?: string;
}

/** SequenceDef is how a sequence counts, every absent attribute taking its neutral default. */
export interface SequenceDef {
  /** The first value it hands out, absent for min ascending and max descending. */
  start?: bigint;
  /** The step between values, absent for 1 and never 0. */
  increment?: bigint;
  /** The lowest value, absent for 1 ascending and for the engine's lowest descending. */
  min?: bigint;
  /** The highest value, absent for the engine's highest ascending and for -1 descending. */
  max?: bigint;
  /** How many values a session reserves at once, absent for 1. */
  cache?: bigint;
  /** Whether it wraps past the last value to the first rather than failing. */
  cycle?: boolean;
}

/** ColumnState is what a column looked like before an alter_column changed it. */
export interface ColumnState {
  /** The prior logical type, absent when the alteration left the type alone. */
  type?: Type;
  /** The prior nullability, absent when the alteration left it alone. */
  nullable?: boolean;
  /** The prior default, absent when the alteration left it alone. */
  default?: Default;
  /** That the column had no default, which is what inverts setting one. */
  no_default?: boolean;
}

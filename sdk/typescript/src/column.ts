// A column, a default, and the two sets docs/ir.md closes.
//
// Both sets are closed by §10.2, so accepting a fifth default function or a sixth referential
// action emits a document the engine's decoder refuses. They are listed here as data as well as
// declared as types, because spec.test.ts reads the document and compares the two.

import type { Type } from "./type.ts";

/** Fn names a default-producing function every driver maps to its own spelling. */
export type Fn = "current_timestamp" | "current_date" | "current_time" | "uuid";

/** FUNCTIONS lists the four neutral default functions docs/ir.md §6.3 closes the set to. */
export const FUNCTIONS = [
  "current_timestamp",
  "current_date",
  "current_time",
  "uuid",
] as const satisfies readonly Fn[];

/** Action is what a foreign key does when its referenced row changes. */
export type Action = "no_action" | "restrict" | "cascade" | "set_null" | "set_default";

/** ACTIONS lists the five referential actions docs/ir.md §6.4 closes the set to. */
export const ACTIONS = [
  "no_action",
  "restrict",
  "cascade",
  "set_null",
  "set_default",
] as const satisfies readonly Action[];

/** Default is a column default: either a literal or a neutral function, never both. */
export interface Default {
  /** A constant value, always carried as a string so a round trip cannot retype it. */
  literal?: string;
  /** One of the neutral functions, which each driver writes in its own dialect. */
  function?: Fn;
}

/** Storage is where a generated column's value is kept: with the row, or computed on every read. */
export type Storage = "stored" | "virtual";

/** STORAGES lists the two storages a generated column has, in the order docs/ir.md states them. */
export const STORAGES = ["stored", "virtual"] as const satisfies readonly Storage[];

/** Identity is how a column numbers itself: by_default keeps a value an insert gives, always refuses one. */
export type Identity = "by_default" | "always";

/** IDENTITIES lists the two identities a column can carry, in the order docs/ir.md states them. */
export const IDENTITIES = ["by_default", "always"] as const satisfies readonly Identity[];

/** Generated is how a column's value is computed: engine SQL, and where it is kept. */
export interface Generated {
  /** The engine SQL the value is computed by, embedded verbatim. */
  expression: string;
  /** Where the value is kept, stored with the row or computed on every read. */
  storage: Storage;
}

/** Column is one column of a table, named with a logical type rather than a native one. */
export interface Column {
  /** The column's name, which is passed through exactly as written. */
  name: string;
  /** The logical type, which the target driver maps to a native one. */
  type: Type;
  /** Whether the column accepts no value; an unqualified column is NOT NULL (§7.2). */
  nullable?: boolean;
  /** The column's default, omitted when it has none. */
  default?: Default;
  /** The column's comment, omitted when it has none and never empty. */
  comment?: string;
  /** How the column's value is computed, omitted when the column holds its own value. */
  generated?: Generated;
  /** How the column numbers itself, omitted when the column holds its own value. */
  identity?: Identity;
}

/** literal returns a default holding the given constant, which the IR always carries as a string. */
export function literal(value: string): Default {
  return { literal: value };
}

/** call returns a default produced by one of the four neutral functions. */
export function call(fn: Fn): Default {
  return { function: fn };
}

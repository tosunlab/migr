// Declaring the desired schema, as the counterpart to a migration.
//
// A migration says what changes; a declaration says what the schema should be. defineSchema brands
// its result so a loader can tell one from any other default export, because nothing relates a
// module's default export to the function that built it -- the same reason load.ts re-checks every
// rule the types already state.

import type { Schema } from "./schema.ts";

/** Declaration describes part of the desired schema, emitting through the Schema it is given. */
export type Declaration = (s: Schema) => void | Promise<void>;

/** SCHEMA_DECLARATION brands a defineSchema result, so a loader tells one from any other default export. */
export const SCHEMA_DECLARATION: unique symbol = Symbol.for("@migr/sdk.schemaDeclaration");

/** SchemaDeclaration is what defineSchema returns: one declaration of the desired schema, carrying its brand. */
export interface SchemaDeclaration {
  /** declare emits the desired schema's operations through the Schema it is given. */
  readonly declare: Declaration;
  /** The brand a loader checks for, so a module that forgot defineSchema is named rather than run. */
  readonly [SCHEMA_DECLARATION]: true;
}

/** defineSchema declares part of the desired schema, which the engine folds its migrations against. */
export function defineSchema(declare: Declaration): SchemaDeclaration {
  return { declare, [SCHEMA_DECLARATION]: true };
}

/** isSchemaDeclaration reports whether a value is a defineSchema result. */
export function isSchemaDeclaration(value: unknown): value is SchemaDeclaration {
  return (
    typeof value === "object" &&
    value !== null &&
    (value as Record<symbol, unknown>)[SCHEMA_DECLARATION] === true
  );
}

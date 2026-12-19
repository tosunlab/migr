// The four chains a migration describes a change through.
//
// The builder is sugar over Schema.apply, never a second path: a chain and the operation written
// out emit the same bytes, which builder.test.ts asserts for all twenty. Nothing is emitted until
// apply, which sends the whole chain in one call and empties it, so applying twice does not emit
// twice.
//
// docs/ir.md §7.2 names two conventions no validation can check, and both are structural here
// rather than remembered: a column is NOT NULL unless the chain says null, and a new table states
// its key inline where an existing one states it as an operation -- different calls, so the wrong
// choice is not spellable.
//
// A change builder is a view of its chain rather than a separate object: Object.create puts the
// chain on its prototype, so its own modifiers are its own and everything else is the chain's. That
// is the Go SDK's struct embedding, and it works here only because every method is a closure over
// the shared builder -- nothing reads `this`, so a view cannot shadow what it inherits.

import type { Action, Column, Default } from "./column.ts";
import type {
  CheckDef,
  ColumnState,
  ColumnsDef,
  ExtensionDef,
  ForeignKeyDef,
  IndexDef,
  IndexKey,
  SequenceDef,
  TableDef,
  ViewDef,
} from "./define.ts";
import type {
  AddForeignKey,
  AddIndex,
  AlterColumn,
  AlterSequence,
  CopyColumn,
  CreateExtension,
  CreateSequence,
  CreateTable,
  CreateView,
  DropCheck,
  DropColumn,
  DropExtension,
  DropForeignKey,
  DropIndex,
  DropPrimaryKey,
  DropSequence,
  DropTable,
  DropUnique,
  DropView,
  Operation,
  Raw,
  SetComment,
  Transform,
} from "./operation.ts";
import type { Type } from "./type.ts";

/** Sink is what a chain hands its operations to, which the window supplies. */
export type Sink = (ops: Operation[]) => Promise<void>;

/** Builder accumulates the operations built against one object until apply drains it. */
export interface Builder {
  /** What the operations act on, for the migration that forgot to apply them. */
  readonly subject: string;
  /** The object's current name, which a rename moves and every view of the chain reads. */
  name: string;
  /** Appends one operation to what this builder is holding. */
  add(op: Operation): void;
  /** Emits everything held and empties the builder, so applying twice does not emit twice. */
  apply(): Promise<void>;
  /** Reports how many operations are built and not yet applied. */
  held(): number;
}

/** newBuilder opens a builder over one object, which the window holds to having been applied. */
export function newBuilder(sink: Sink, subject: string, name: string): Builder {
  let held: Operation[] = [];

  return {
    subject,
    name,
    add(op: Operation): void {
      held.push(op);
    },
    apply(): Promise<void> {
      const sending = held;
      held = [];

      return sink(sending);
    },
    held(): number {
      return held.length;
    },
  };
}

/** TableChain is a change to an existing table, built up and then applied in one call. */
export interface TableChain {
  /** The table these changes act on, which a rename moves. */
  readonly name: string;
  /** Emits everything built against this table. */
  apply(): Promise<void>;
  /** Removes the table and everything in it, which was makes reversible. */
  drop(): Recorded<TableDef>;
  /** Renames the table, and every later change in the chain names it by its new name. */
  renameTo(to: string): TableChain;
  /** Adds a column, which is NOT NULL unless the chain says null. */
  addColumn(name: string, type: Type): ColumnChange;
  /** Removes a column and the data it holds, which was makes reversible. */
  dropColumn(name: string): Recorded<Column>;
  /** Renames a column, preserving its data. */
  renameColumn(from: string, to: string): TableChain;
  /** Changes a column's type, nullability, or default; at least one is required. */
  alterColumn(name: string): AlterChange;
  /** Creates an index over the given columns, which where and unique qualify. */
  addIndex(name: string, ...columns: string[]): IndexChange;
  /** Creates an index over key parts, each key or expr, which where and unique qualify. */
  addIndexOn(name: string, ...keys: IndexKey[]): IndexChange;
  /** Removes an index, which was makes reversible. */
  dropIndex(name: string): Recorded<IndexDef>;
  /** References another table's columns, which onDelete and onUpdate qualify. */
  addForeignKey(
    name: string,
    columns: string[],
    referencesTable: string,
    referencesColumns: string[],
  ): ForeignKeyChange;
  /** Removes a foreign key, which was makes reversible. */
  dropForeignKey(name: string): Recorded<ForeignKeyDef>;
  /** Adds a unique constraint over the given columns. */
  addUnique(name: string, ...columns: string[]): TableChain;
  /** Removes a unique constraint, which was makes reversible. */
  dropUnique(name: string): Recorded<ColumnsDef>;
  /** Adds a check constraint whose expression is engine SQL and does not port. */
  addCheck(name: string, expression: string): TableChain;
  /** Removes a check constraint, which was makes reversible. */
  dropCheck(name: string): Recorded<CheckDef>;
  /** Keys a table that already exists; a new table states its key inline. */
  addPrimaryKey(name: string, ...columns: string[]): TableChain;
  /** Removes a table's primary key, which was makes reversible. */
  dropPrimaryKey(name: string): Recorded<ColumnsDef>;
  /** Fills the NULLs of a column with a literal or a neutral function, and touches nothing else. */
  backfill(column: string, type: Type, value: Default): TableChain;
  /** Rewrites a column of every row from another column, through a neutral function. */
  transform(column: string, type: Type, from: string, fn: Transform): TableChain;
  /** Inserts every row of this table into another, column by named column. */
  copyInto(to: string, ...columns: CopyColumn[]): TableChain;
  /** Sets or replaces the table's own comment, which was or wasNone makes reversible. */
  comment(text: string): CommentChange;
  /** Sets or replaces a column's comment, which was or wasNone makes reversible. */
  commentColumn(column: string, text: string): CommentChange;
  /** Removes the table's own comment, which was or wasNone makes reversible. */
  uncomment(): CommentChange;
  /** Removes a column's comment, which was or wasNone makes reversible. */
  uncommentColumn(column: string): CommentChange;
}

/** Recorded is a change that may record what it replaced, so that a rollback can restore it. */
export interface Recorded<T> extends TableChain {
  /** Records what the operation replaced; without it the operation cannot be undone. */
  was(prior: T): TableChain;
}

/** CommentChange is a comment being set or removed, and what it may record about the one it replaced. */
export interface CommentChange extends TableChain {
  /** Records the comment this change replaced, without which it cannot be undone. */
  was(prior: string): TableChain;
  /** Records that there was no comment before, which is what inverts setting one. */
  wasNone(): TableChain;
}

/** IndexChange is an index being added, and the predicate and uniqueness it may carry. */
export interface IndexChange extends TableChain {
  /** Makes the index partial, covering only the rows its predicate (engine SQL) selects. */
  where(predicate: string): IndexChange;
  /** Makes the index reject duplicates, which over plain columns covering every row is addUnique. */
  unique(): IndexChange;
}

/** ColumnChange is a column being added to an existing table, and the modifiers it accepts. */
export interface ColumnChange extends TableChain {
  /** Makes the column accept no value, which a column does not by default. */
  null(): ColumnChange;
  /** Makes the column require a value, which is what an unqualified column already is. */
  notNull(): ColumnChange;
  /** Gives the column a default, built with literal or call. */
  default(value: Default): ColumnChange;
  /** Gives the added column its own comment, carried inline rather than as a later set_comment. */
  commented(text: string): ColumnChange;
  /** Computes the column from engine SQL and keeps the value with the row. */
  generatedStored(expression: string): ColumnChange;
  /** Computes the column from engine SQL on every read and keeps nothing. */
  generatedVirtual(expression: string): ColumnChange;
  /** Numbers the column from a counter, keeping a value an insert gives and assigning one it omits. */
  identity(): ColumnChange;
  /** Numbers the column from a counter and refuses a value an insert gives, which PostgreSQL alone enforces. */
  identityAlways(): ColumnChange;
}

/** AlterChange is a change to an existing column, and what it may record about the prior state. */
export interface AlterChange extends TableChain {
  /** Changes the column's logical type, which is the change that may lose data. */
  type(of: Type): AlterChange;
  /** Makes the column accept no value. */
  null(): AlterChange;
  /** Makes the column require a value. */
  notNull(): AlterChange;
  /** Gives the column a default, built with literal or call. */
  default(value: Default): AlterChange;
  /** Removes the column's existing default, which an absent default would not. */
  dropDefault(): AlterChange;
  /** Records the column's prior logical type, without which a retype cannot be undone. */
  wasType(of: Type): AlterChange;
  /** Records the column's prior nullability. */
  wasNullable(nullable: boolean): AlterChange;
  /** Records the column's prior default. */
  wasDefault(value: Default): AlterChange;
  /** Records that the column had no default, which is what inverts setting one. */
  wasNoDefault(): AlterChange;
}

/** ForeignKeyChange is a foreign key being added, and the referential actions it may carry. */
export interface ForeignKeyChange extends TableChain {
  /** Says what happens to a referencing row when its referent is deleted. */
  onDelete(action: Action): ForeignKeyChange;
  /** Says what happens to a referencing row when its referent's key changes. */
  onUpdate(action: Action): ForeignKeyChange;
}

/** NewTable is a table being created, with its columns and, optionally, its primary key. */
export interface NewTable {
  /** Emits the table being created. */
  apply(): Promise<void>;
  /** Declares a column, which is NOT NULL unless the chain says null. */
  column(name: string, type: Type): NewColumn;
  /** States the new table's key inline, which is how a new table states one. */
  primaryKey(...columns: string[]): NewTable;
  /** Gives the new table its own comment, carried inline rather than as a later set_comment. */
  commented(text: string): NewTable;
}

/** NewColumn is a column of a table being created, and the modifiers it accepts. */
export interface NewColumn extends NewTable {
  /** Makes the column accept no value, which a column does not by default. */
  null(): NewColumn;
  /** Makes the column require a value, which is what an unqualified column already is. */
  notNull(): NewColumn;
  /** Gives the column a default, built with literal or call. */
  default(value: Default): NewColumn;
  /** Gives the column its own comment, which a created table carries inline. */
  commented(text: string): NewColumn;
  /** Computes the column from engine SQL and keeps the value with the row. */
  generatedStored(expression: string): NewColumn;
  /** Computes the column from engine SQL on every read and keeps nothing. */
  generatedVirtual(expression: string): NewColumn;
  /** Numbers the column from a counter, keeping a value an insert gives and assigning one it omits. */
  identity(): NewColumn;
  /** Numbers the column from a counter and refuses a value an insert gives, which PostgreSQL alone enforces. */
  identityAlways(): NewColumn;
}

/** ViewChain is a change to a view, built up and then applied in one call. */
export interface ViewChain {
  /** The view these changes act on. */
  readonly name: string;
  /** Emits everything built against this view. */
  apply(): Promise<void>;
  /** Defines the view, whose query is engine SQL and does not port. */
  create(query: string): ViewChain;
  /** Overwrites an existing view, which was makes reversible. */
  replace(query: string): ViewRecord;
  /** Removes the view, which was makes reversible. */
  drop(): ViewRecord;
}

/** ViewRecord is a view change that may record the query it replaced. */
export interface ViewRecord extends ViewChain {
  /** Records the query the view was defined by; without it the change cannot be undone. */
  was(query: string): ViewChain;
}

/** SequenceChain is a change to a stand-alone sequence, built up and then applied in one call. */
export interface SequenceChain {
  /** The sequence these changes act on. */
  readonly name: string;
  /** Emits everything built against this sequence. */
  apply(): Promise<void>;
  /** Defines how the sequence counts, an attribute left out taking its neutral default. */
  create(def: SequenceDef): SequenceChain;
  /** Restates how the sequence counts, leaving the value it reached in place, which was makes reversible. */
  alter(def: SequenceDef): SequenceRecord;
  /** Removes the sequence, and with it the value it reached, which was makes reversible. */
  drop(): SequenceRecord;
}

/** SequenceRecord is a sequence change that may record how the sequence counted before it. */
export interface SequenceRecord extends SequenceChain {
  /** Records how the sequence counted before this change; without it the change cannot be undone. */
  was(prior: SequenceDef): SequenceChain;
}

/** ExtensionChain is a change to a database extension, built up and then applied in one call. */
export interface ExtensionChain {
  /** The extension these changes act on. */
  readonly name: string;
  /** Emits everything built against this extension. */
  apply(): Promise<void>;
  /** Installs the extension at the version the server installs by default. */
  create(): ExtensionChain;
  /** Installs the extension at the version named, rather than the server's default. */
  createVersion(version: string): ExtensionChain;
  /** Removes the extension, and with it everything it installed, which was makes reversible. */
  drop(): ExtensionRecord;
}

/** ExtensionRecord is an extension change that may record the version it was installed at before it. */
export interface ExtensionRecord extends ExtensionChain {
  /** Records the version the extension was installed at; without it the drop cannot be undone. */
  was(version: string): ExtensionChain;
  /** Records that the extension was installed at the server's default version, which the drop can undo. */
  wasDefault(): ExtensionChain;
}

/** Statements are raw statements addressed to one engine by name, the IR's escape hatch. */
export interface Statements {
  /** Emits every statement built here. */
  apply(): Promise<void>;
  /** Adds one more statement, in the named engine's own dialect. */
  raw(driver: string, sql: string): Statements;
  /** Declares that the statement just added cannot run inside a transaction. */
  noTransaction(): Statements;
}

/** columns names the columns a dropped index, unique constraint, or primary key covered. */
export function columns(...names: string[]): ColumnsDef {
  return { columns: names };
}

/** key names a column part of an index key, which an expression index lists among its parts. */
export function key(column: string): IndexKey {
  return { column };
}

/** expr names an expression part of an index key, written in the engine's own SQL. */
export function expr(expression: string): IndexKey {
  return { expression };
}

/** indexChange returns the predicate and uniqueness an index being added may carry. */
function indexChange(chain: TableChain, op: AddIndex): IndexChange {
  const change: IndexChange = extend(chain, {
    where: (predicate: string): IndexChange => {
      op.where = predicate;

      return change;
    },
    unique: (): IndexChange => {
      op.unique = true;

      return change;
    },
  });

  return change;
}

/** canonicaliseKeys spells a key of only columns as columns, so every index has one spelling. */
function canonicaliseKeys(op: AddIndex, keys: IndexKey[]): void {
  if (keys.some((part) => part.expression !== undefined)) {
    op.keys = keys;

    return;
  }

  op.columns = keys.map((part) => part.column ?? "");
}

/** extend returns a view of one chain that carries its own modifiers, as Go's embedding does. */
function extend<P extends object, E extends object>(chain: P, modifiers: E): P & E {
  return Object.assign(Object.create(chain) as P, modifiers);
}

/** tableChain opens a chain over a table that already exists. */
export function tableChain(build: Builder): TableChain {
  const chain: TableChain = {
    get name(): string {
      return build.name;
    },
    apply: () => build.apply(),
    backfill: (column: string, type: Type, value: Default) => {
      build.add({ op: "data_backfill", table: build.name, column, type, value });

      return chain;
    },
    transform: (column: string, type: Type, from: string, fn: Transform) => {
      build.add({ op: "data_transform", table: build.name, column, type, from, function: fn });

      return chain;
    },
    copyInto: (to: string, ...columns: CopyColumn[]) => {
      build.add({ op: "data_copy", from: build.name, to, columns });

      return chain;
    },
    comment: (text: string) => commentChange(chain, build, { comment: text }),
    commentColumn: (column: string, text: string) =>
      commentChange(chain, build, { column, comment: text }),
    uncomment: () => commentChange(chain, build, {}),
    uncommentColumn: (column: string) => commentChange(chain, build, { column }),
    drop: () => {
      const op: DropTable = { op: "drop_table", table: build.name };
      build.add(op);

      return recorded<TableDef>(chain, (prior) => {
        op.from = prior;
      });
    },
    renameTo: (to: string) => {
      build.add({ op: "rename_table", from: build.name, to });
      build.name = to;

      return chain;
    },
    addColumn: (name: string, type: Type) => {
      const column: Column = { name, type };
      build.add({ op: "add_column", table: build.name, column });

      return columnChange(chain, column);
    },
    dropColumn: (name: string) => {
      const op: DropColumn = { op: "drop_column", table: build.name, column: name };
      build.add(op);

      return recorded<Column>(chain, (prior) => {
        op.from = prior;
      });
    },
    renameColumn: (from: string, to: string) => {
      build.add({ op: "rename_column", table: build.name, from, to });

      return chain;
    },
    alterColumn: (name: string) => {
      const op: AlterColumn = { op: "alter_column", table: build.name, column: name };
      build.add(op);

      return alterChange(chain, op);
    },
    addIndex: (name: string, ...over: string[]) => {
      const op: AddIndex = { op: "add_index", table: build.name, name, columns: over };
      build.add(op);

      return indexChange(chain, op);
    },
    addIndexOn: (name: string, ...keys: IndexKey[]) => {
      const op: AddIndex = { op: "add_index", table: build.name, name };
      canonicaliseKeys(op, keys);
      build.add(op);

      return indexChange(chain, op);
    },
    dropIndex: (name: string) => {
      const op: DropIndex = { op: "drop_index", table: build.name, name };
      build.add(op);

      return recorded<IndexDef>(chain, (prior) => {
        op.from = prior;
      });
    },
    addForeignKey: (
      name: string,
      over: string[],
      referencesTable: string,
      referencesColumns: string[],
    ) => {
      const op: AddForeignKey = {
        op: "add_foreign_key",
        table: build.name,
        name,
        columns: over,
        references_table: referencesTable,
        references_columns: referencesColumns,
      };
      build.add(op);

      return foreignKeyChange(chain, op);
    },
    dropForeignKey: (name: string) => {
      const op: DropForeignKey = { op: "drop_foreign_key", table: build.name, name };
      build.add(op);

      return recorded<ForeignKeyDef>(chain, (prior) => {
        op.from = prior;
      });
    },
    addUnique: (name: string, ...over: string[]) => {
      build.add({ op: "add_unique", table: build.name, name, columns: over });

      return chain;
    },
    dropUnique: (name: string) => {
      const op: DropUnique = { op: "drop_unique", table: build.name, name };
      build.add(op);

      return recorded<ColumnsDef>(chain, (prior) => {
        op.from = prior;
      });
    },
    addCheck: (name: string, expression: string) => {
      build.add({ op: "add_check", table: build.name, name, expression });

      return chain;
    },
    dropCheck: (name: string) => {
      const op: DropCheck = { op: "drop_check", table: build.name, name };
      build.add(op);

      return recorded<CheckDef>(chain, (prior) => {
        op.from = prior;
      });
    },
    addPrimaryKey: (name: string, ...over: string[]) => {
      build.add({ op: "add_primary_key", table: build.name, name, columns: over });

      return chain;
    },
    dropPrimaryKey: (name: string) => {
      const op: DropPrimaryKey = { op: "drop_primary_key", table: build.name, name };
      build.add(op);

      return recorded<ColumnsDef>(chain, (prior) => {
        op.from = prior;
      });
    },
  };

  return chain;
}

/** commentChange adds one set_comment and returns the change that records what it replaced. */
function commentChange(
  chain: TableChain,
  build: Builder,
  of: { column?: string; comment?: string },
): CommentChange {
  const op: SetComment = { op: "set_comment", table: build.name, ...of };
  build.add(op);

  return extend(chain, {
    was: (prior: string): TableChain => {
      op.from = { comment: prior };

      return chain;
    },
    wasNone: (): TableChain => {
      op.from = {};

      return chain;
    },
  });
}

/** recorded returns a change that may record what it replaced, over the chain that built it. */
function recorded<T>(chain: TableChain, record: (prior: T) => void): Recorded<T> {
  const change: Recorded<T> = extend(chain, {
    was: (prior: T): TableChain => {
      record(prior);

      return chain;
    },
  });

  return change;
}

/** columnChange returns the modifiers a column being added accepts, over the chain that added it. */
function columnChange(chain: TableChain, column: Column): ColumnChange {
  const change: ColumnChange = extend(chain, {
    null: (): ColumnChange => {
      column.nullable = true;

      return change;
    },
    notNull: (): ColumnChange => {
      column.nullable = false;

      return change;
    },
    default: (value: Default): ColumnChange => {
      column.default = value;

      return change;
    },
    commented: (text: string): ColumnChange => {
      column.comment = text;

      return change;
    },
    generatedStored: (expression: string): ColumnChange => {
      column.generated = { expression, storage: "stored" };

      return change;
    },
    generatedVirtual: (expression: string): ColumnChange => {
      column.generated = { expression, storage: "virtual" };

      return change;
    },
    identity: (): ColumnChange => {
      column.identity = "by_default";

      return change;
    },
    identityAlways: (): ColumnChange => {
      column.identity = "always";

      return change;
    },
  });

  return change;
}

/** alterChange returns the modifiers an alteration accepts, and what it may record. */
function alterChange(chain: TableChain, op: AlterColumn): AlterChange {
  const prior = (): ColumnState => (op.from ??= {});

  const change: AlterChange = extend(chain, {
    type: (of: Type): AlterChange => {
      op.type = of;

      return change;
    },
    null: (): AlterChange => {
      op.nullable = true;

      return change;
    },
    notNull: (): AlterChange => {
      op.nullable = false;

      return change;
    },
    default: (value: Default): AlterChange => {
      op.default = value;

      return change;
    },
    dropDefault: (): AlterChange => {
      op.drop_default = true;

      return change;
    },
    wasType: (of: Type): AlterChange => {
      prior().type = of;

      return change;
    },
    wasNullable: (nullable: boolean): AlterChange => {
      prior().nullable = nullable;

      return change;
    },
    wasDefault: (value: Default): AlterChange => {
      prior().default = value;

      return change;
    },
    wasNoDefault: (): AlterChange => {
      prior().no_default = true;

      return change;
    },
  });

  return change;
}

/** foreignKeyChange returns the referential actions a foreign key being added may carry. */
function foreignKeyChange(chain: TableChain, op: AddForeignKey): ForeignKeyChange {
  const change: ForeignKeyChange = extend(chain, {
    onDelete: (action: Action): ForeignKeyChange => {
      op.on_delete = action;

      return change;
    },
    onUpdate: (action: Action): ForeignKeyChange => {
      op.on_update = action;

      return change;
    },
  });

  return change;
}

/** newTableChain opens a chain over a table being created, which states its key inline. */
export function newTableChain(build: Builder, op: CreateTable): NewTable {
  const chain: NewTable = {
    apply: () => build.apply(),
    column: (name: string, type: Type) => {
      const column: Column = { name, type };
      op.columns.push(column);

      return newColumn(chain, column);
    },
    primaryKey: (...over: string[]) => {
      op.primary_key = over;

      return chain;
    },
    commented: (text: string) => {
      op.comment = text;

      return chain;
    },
  };

  return chain;
}

/** newColumn returns the modifiers a column of a table being created accepts. */
function newColumn(chain: NewTable, column: Column): NewColumn {
  const change: NewColumn = extend(chain, {
    null: (): NewColumn => {
      column.nullable = true;

      return change;
    },
    notNull: (): NewColumn => {
      column.nullable = false;

      return change;
    },
    default: (value: Default): NewColumn => {
      column.default = value;

      return change;
    },
    commented: (text: string): NewColumn => {
      column.comment = text;

      return change;
    },
    generatedStored: (expression: string): NewColumn => {
      column.generated = { expression, storage: "stored" };

      return change;
    },
    generatedVirtual: (expression: string): NewColumn => {
      column.generated = { expression, storage: "virtual" };

      return change;
    },
    identity: (): NewColumn => {
      column.identity = "by_default";

      return change;
    },
    identityAlways: (): NewColumn => {
      column.identity = "always";

      return change;
    },
  });

  return change;
}

/** viewChain opens a chain over a view. */
export function viewChain(build: Builder): ViewChain {
  const chain: ViewChain = {
    get name(): string {
      return build.name;
    },
    apply: () => build.apply(),
    create: (query: string) => {
      build.add({ op: "create_view", view: build.name, query });

      return chain;
    },
    replace: (query: string) => {
      const op: CreateView = {
        op: "create_view",
        view: build.name,
        query,
        or_replace: true,
      };
      build.add(op);

      return viewRecord(chain, (prior) => {
        op.from = prior;
      });
    },
    drop: () => {
      const op: DropView = { op: "drop_view", view: build.name };
      build.add(op);

      return viewRecord(chain, (prior) => {
        op.from = prior;
      });
    },
  };

  return chain;
}

/** viewRecord returns a view change that may record the query it replaced. */
function viewRecord(chain: ViewChain, record: (prior: ViewDef) => void): ViewRecord {
  const change: ViewRecord = extend(chain, {
    was: (query: string): ViewChain => {
      record({ query });

      return chain;
    },
  });

  return change;
}

/** sequenceChain opens a chain over a stand-alone sequence. */
export function sequenceChain(build: Builder): SequenceChain {
  const chain: SequenceChain = {
    get name(): string {
      return build.name;
    },
    apply: () => build.apply(),
    create: (def: SequenceDef) => {
      const op: CreateSequence = { op: "create_sequence", sequence: build.name, ...def };
      build.add(op);

      return chain;
    },
    alter: (def: SequenceDef) => {
      const op: AlterSequence = { op: "alter_sequence", sequence: build.name, set: def };
      build.add(op);

      return sequenceRecord(chain, (prior) => {
        op.from = prior;
      });
    },
    drop: () => {
      const op: DropSequence = { op: "drop_sequence", sequence: build.name };
      build.add(op);

      return sequenceRecord(chain, (prior) => {
        op.from = prior;
      });
    },
  };

  return chain;
}

/** sequenceRecord returns a sequence change that may record how it counted before. */
function sequenceRecord(
  chain: SequenceChain,
  record: (prior: SequenceDef) => void,
): SequenceRecord {
  const change: SequenceRecord = extend(chain, {
    was: (prior: SequenceDef): SequenceChain => {
      record(prior);

      return chain;
    },
  });

  return change;
}

/** extensionChain opens a chain over a database extension. */
export function extensionChain(build: Builder): ExtensionChain {
  const chain: ExtensionChain = {
    get name(): string {
      return build.name;
    },
    apply: () => build.apply(),
    create: () => {
      const op: CreateExtension = { op: "create_extension", extension: build.name };
      build.add(op);

      return chain;
    },
    createVersion: (version: string) => {
      const op: CreateExtension = { op: "create_extension", extension: build.name, version };
      build.add(op);

      return chain;
    },
    drop: () => {
      const op: DropExtension = { op: "drop_extension", extension: build.name };
      build.add(op);

      return extensionRecord(chain, (prior) => {
        op.from = prior;
      });
    },
  };

  return chain;
}

/** extensionRecord returns an extension change that may record the version it was installed at before. */
function extensionRecord(
  chain: ExtensionChain,
  record: (prior: ExtensionDef) => void,
): ExtensionRecord {
  const change: ExtensionRecord = extend(chain, {
    was: (version: string): ExtensionChain => {
      record({ version });

      return chain;
    },
    wasDefault: (): ExtensionChain => {
      record({});

      return chain;
    },
  });

  return change;
}

/** statementsChain opens a chain of raw statements, each addressed to one engine by name. */
export function statementsChain(build: Builder): Statements {
  let last: Raw | undefined;
  const chain: Statements = {
    apply: () => build.apply(),
    raw: (driver: string, sql: string) => {
      last = { op: "raw", driver, sql };
      build.add(last);

      return chain;
    },
    noTransaction: () => {
      if (last !== undefined) {
        last.no_transaction = true;
      }

      return chain;
    },
  };

  return chain;
}

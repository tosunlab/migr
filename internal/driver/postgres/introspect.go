package postgres

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/tosunlab/migr/internal/history"
	"github.com/tosunlab/migr/internal/schema"
)

// sequenceQuery reads every stand-alone sequence of the namespace, less the ones a column or an extension owns and migr's own.
const sequenceQuery = `
SELECT c.relname, s.seqstart, s.seqincrement, s.seqmin, s.seqmax, s.seqcache, s.seqcycle,
       format_type(s.seqtypid, NULL)
  FROM pg_sequence s
  JOIN pg_class c ON c.oid = s.seqrelid
  JOIN pg_namespace n ON n.oid = c.relnamespace
 WHERE n.nspname = current_schema() AND c.relname NOT IN ($1, $2, $3, $4, $5, $6, $7, $8)
   AND NOT EXISTS (SELECT 1 FROM pg_depend d
                    WHERE d.objid = c.oid AND d.classid = 'pg_class'::regclass
                      AND d.deptype IN ('a', 'i', 'e'))
 ORDER BY c.relname`

// extensionQuery reads every extension installed into the namespace, each at the version it is installed at.
const extensionQuery = `
SELECT e.extname, e.extversion
  FROM pg_extension e
  JOIN pg_namespace n ON n.oid = e.extnamespace
 WHERE n.nspname = current_schema()
 ORDER BY e.extname`

// includedColumns names index x's INCLUDE columns, the indkey positions past indnkeyatts, comma-separated and empty where it has none.
const includedColumns = `array_to_string(ARRAY(
         SELECT ia.attname FROM unnest(x.indkey::int2[]) WITH ORDINALITY AS ik(attnum, ord)
           JOIN pg_attribute ia ON ia.attrelid = x.indrelid AND ia.attnum = ik.attnum
          WHERE ik.ord > x.indnkeyatts ORDER BY ik.ord), ', ')`

// The four probes one snapshot is built from, each over the namespace the session is pointed at.
//
// current_schema() rather than Options.Schema: migr.yaml need not name one, and an unset schema
// leaves the search path to the server, so the namespace is asked for rather than assumed. The bound
// parameters are the tables migr records its own runs, seeds and checkpoints in, which a differ
// would otherwise propose dropping -- their indexes go with them, not being reported independently.
const (
	relationQuery = `
SELECT c.relkind::text, c.relname, coalesce(pg_get_viewdef(c.oid), ''), c.relispartition,
       coalesce(obj_description(c.oid, 'pg_class'), '')
  FROM pg_class c
  JOIN pg_namespace n ON n.oid = c.relnamespace
 WHERE n.nspname = current_schema() AND c.relkind IN ('r', 'p', 'v', 'm') AND c.relname NOT IN ($1, $2, $3, $4, $5, $6, $7, $8)
   AND NOT EXISTS (SELECT 1 FROM pg_depend de
                    WHERE de.objid = c.oid AND de.classid = 'pg_class'::regclass AND de.deptype = 'e')
 ORDER BY c.relname`

	columnQuery = `
SELECT c.relname, a.attname, format_type(a.atttypid, a.atttypmod), a.attnotnull,
       coalesce(pg_get_expr(d.adbin, d.adrelid), ''), a.attgenerated::text, a.attidentity::text,
       coalesce(co.collname, ''), coalesce(col_description(a.attrelid, a.attnum), ''),
       CASE WHEN tp.typtype = 'e' THEN (SELECT array_agg(e.enumlabel ORDER BY e.enumsortorder)
            FROM pg_enum e WHERE e.enumtypid = a.atttypid) END,
       iseq.seqstart, iseq.seqincrement, iseq.seqmin, iseq.seqmax, iseq.seqcache, iseq.seqcycle
  FROM pg_attribute a
  JOIN pg_class c ON c.oid = a.attrelid
  JOIN pg_namespace n ON n.oid = c.relnamespace
  JOIN pg_type tp ON tp.oid = a.atttypid
  LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
  LEFT JOIN pg_collation co ON co.oid = a.attcollation AND co.collname <> 'default'
  LEFT JOIN pg_depend idep ON idep.classid = 'pg_class'::regclass AND idep.deptype = 'i'
        AND idep.refclassid = 'pg_class'::regclass AND idep.refobjid = a.attrelid
        AND idep.refobjsubid = a.attnum
  LEFT JOIN pg_sequence iseq ON iseq.seqrelid = idep.objid
 WHERE n.nspname = current_schema() AND a.attnum > 0 AND NOT a.attisdropped
   AND c.relkind IN ('r', 'p') AND c.relname NOT IN ($1, $2, $3, $4, $5, $6, $7, $8)
 ORDER BY c.relname, a.attnum`

	constraintQuery = `
SELECT t.relname, c.conname, c.contype::text, c.condeferrable,
       coalesce(f.relname, ''), c.confdeltype::text, c.confupdtype::text,
       coalesce(a.attname, ''), coalesce(fa.attname, ''),
       coalesce(pg_get_constraintdef(c.oid), ''), coalesce(` + includedColumns + `, '')
  FROM pg_constraint c
  JOIN pg_class t ON t.oid = c.conrelid
  JOIN pg_namespace n ON n.oid = t.relnamespace
  LEFT JOIN pg_class f ON f.oid = c.confrelid
  LEFT JOIN pg_index x ON x.indexrelid = c.conindid AND c.contype IN ('p', 'u')
  LEFT JOIN LATERAL unnest(c.conkey) WITH ORDINALITY AS k(attnum, ord) ON true
  LEFT JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = k.attnum
  LEFT JOIN pg_attribute fa ON fa.attrelid = c.confrelid AND fa.attnum = c.confkey[k.ord]
 WHERE n.nspname = current_schema() AND c.contype IN ('p', 'u', 'c', 'f') AND t.relname NOT IN ($1, $2, $3, $4, $5, $6, $7, $8)
 ORDER BY t.relname, c.conname, k.ord`

	indexQuery = `
SELECT t.relname, i.relname, x.indisunique,
       coalesce(pg_get_expr(x.indpred, x.indrelid), ''), x.indkey[s] = 0,
       coalesce(a.attname, ''),
       CASE WHEN x.indkey[s] = 0 THEN pg_get_indexdef(x.indexrelid, (s + 1)::int, true) ELSE '' END,
       (x.indoption[s] & 1) = 1, NOT x.indisvalid,
       am.amname, (x.indoption[s] & 2) = 2,
       coalesce(oc.opcname, ''), coalesce(ic.collname, ''), x.indnullsnotdistinct, ` + includedColumns + `
  FROM pg_index x
  JOIN pg_class i ON i.oid = x.indexrelid
  JOIN pg_class t ON t.oid = x.indrelid
  JOIN pg_namespace n ON n.oid = t.relnamespace
  JOIN pg_am am ON am.oid = i.relam
  CROSS JOIN LATERAL generate_subscripts(x.indkey, 1) AS s
  LEFT JOIN pg_attribute a ON a.attrelid = x.indrelid AND a.attnum = x.indkey[s]
  LEFT JOIN pg_opclass oc ON oc.oid = x.indclass[s] AND NOT oc.opcdefault
  LEFT JOIN pg_collation ic ON ic.oid = x.indcollation[s] AND ic.collname <> 'default'
 WHERE n.nspname = current_schema() AND t.relname NOT IN ($1, $2, $3, $4, $5, $6, $7, $8)
   AND s < x.indnkeyatts
   AND NOT EXISTS (SELECT 1 FROM pg_constraint o
                    WHERE o.conindid = x.indexrelid AND o.conrelid = x.indrelid
                      AND o.contype IN ('p', 'u', 'x'))
 ORDER BY t.relname, i.relname, s`
)

// The pg_class relkinds a snapshot reads, each of which holds a name in one namespace.
const (
	relkindPartitioned  = "p"
	relkindView         = "v"
	relkindMaterialized = "m"
)

// The pg_constraint contypes a snapshot reads, which are the four the operation set can express.
const (
	contypePrimaryKey = "p"
	contypeUnique     = "u"
	contypeCheck      = "c"
	contypeForeignKey = "f"
)

// Introspect reads the session's own namespace back, less the table migr records its own runs in.
func (c *pgConn) Introspect(ctx context.Context) (*schema.Snapshot, error) {
	relations, err := c.readRelations(ctx)
	if err != nil {
		return nil, err
	}

	columns, err := c.readColumns(ctx)
	if err != nil {
		return nil, err
	}

	constraints, err := c.readConstraints(ctx)
	if err != nil {
		return nil, err
	}

	indexes, err := c.readIndexes(ctx)
	if err != nil {
		return nil, err
	}

	snapshot := assemble(relations, columns, constraints, indexes)

	if snapshot.Sequences, err = c.readSequences(ctx); err != nil {
		return nil, err
	}

	if snapshot.Extensions, err = c.readExtensions(ctx); err != nil {
		return nil, err
	}

	if err := snapshot.Validate(); err != nil {
		return nil, fmt.Errorf("%w: this driver read a snapshot it cannot stand behind: %w",
			ErrIntrospect, err)
	}

	return snapshot, nil
}

// readSequences reads every stand-alone sequence of the namespace back as the model holds it.
func (c *pgConn) readSequences(ctx context.Context) ([]schema.Sequence, error) {
	rows, err := c.probe(ctx, sequenceQuery)
	if err != nil {
		return nil, err
	}

	var sequences []schema.Sequence

	for rows.Next() {
		var (
			name, typ                           string
			start, increment, minv, maxv, cache int64
			cycle                               bool
		)

		if err := rows.Scan(&name, &start, &increment, &minv, &maxv, &cache, &cycle, &typ); err != nil {
			return nil, c.failedProbe("the sequences", err)
		}

		sequences = append(sequences, sequenceOf(name, start, increment, minv, maxv, cache, cycle, typ))
	}

	return sequences, c.finished(rows, "the sequences")
}

// sequenceOf reads one catalog row back as a sequence, opening the bound the engine holds at its extreme.
func sequenceOf(name string, start, increment, minv, maxv, cache int64, cycle bool, typ string,
) schema.Sequence {
	def := schema.SequenceDef{
		Start: &start, Increment: &increment, Min: &minv, Max: &maxv, Cache: &cache, Cycle: cycle,
	}

	if def.Ascending() && maxv == math.MaxInt64 {
		def.Max = nil
	}

	if !def.Ascending() && minv == math.MinInt64 {
		def.Min = nil
	}

	return schema.Sequence{Name: name, SequenceDef: def, Beyond: sequenceBeyond(typ)}
}

// sequenceBeyond marks a sequence that counts in a type narrower than the int64 every operation here creates.
func sequenceBeyond(typ string) *schema.Unrepresented {
	if typ == "bigint" {
		return nil
	}

	return &schema.Unrepresented{Detail: "PostgreSQL counts it in " + typ + ", narrower than the " +
		"int64 every sequence this operation set creates"}
}

// readExtensions reads every extension installed into the namespace back as the model holds it.
func (c *pgConn) readExtensions(ctx context.Context) ([]schema.Extension, error) {
	rows, err := c.runner().Query(ctx, extensionQuery)
	if err != nil {
		return nil, c.failedProbe("the extensions", err)
	}

	var extensions []schema.Extension

	for rows.Next() {
		var name, version string
		if err := rows.Scan(&name, &version); err != nil {
			return nil, c.failedProbe("the extensions", err)
		}

		extensions = append(extensions, extensionOf(name, version))
	}

	return extensions, c.finished(rows, "the extensions")
}

// extensionOf reads one catalog row back as an extension, always stating the version it is installed at.
func extensionOf(name, version string) schema.Extension {
	return schema.Extension{Name: name, ExtensionDef: schema.ExtensionDef{Version: &version}}
}

// relation is one named thing in the namespace, which is a table, a view, or something marked.
type relation struct {
	// kind is the relkind the catalog records, which decides whether it is a table or a view.
	kind string
	// name is its own name, unqualified, as the operations name it.
	name string
	// definition is the view body, which the catalog holds for a view and nothing else.
	definition string
	// partition reports whether it is a partition of another table, which no operation creates.
	partition bool
	// comment is the comment the catalog records on it, which an empty string says is none.
	comment string
}

// assemble joins what the four probes answered into one snapshot, in the order names sort.
func assemble(relations []relation, columns map[string][]schema.Column,
	constraints map[string]*constrained, indexes map[string]*indexed,
) *schema.Snapshot {
	snapshot := &schema.Snapshot{}

	for _, found := range relations {
		if found.kind == relkindView || found.kind == relkindMaterialized {
			snapshot.Views = append(snapshot.Views, viewOf(found))

			continue
		}

		snapshot.Tables = append(snapshot.Tables,
			tableOf(found, columns[found.name], constraints[found.name], indexes[found.name]))
	}

	return snapshot
}

// viewOf reads a view back, marking a materialized one, which no operation can create.
func viewOf(found relation) schema.View {
	view := schema.View{Name: found.name, Query: found.definition}

	if found.kind == relkindMaterialized {
		view.Beyond = &schema.Unrepresented{Detail: "PostgreSQL records it as a materialized " +
			"view, which no operation can create"}
	}

	return view
}

// tableOf joins one table's columns, constraints and indexes into the table they describe.
func tableOf(found relation, columns []schema.Column, holds *constrained,
	carries *indexed,
) schema.Table {
	table := schema.Table{Name: found.name, Columns: columns, Comment: found.comment}

	if holds != nil {
		table.PrimaryKey, table.Uniques = holds.key, holds.uniques
		table.Checks, table.ForeignKeys = holds.checks, holds.keys
	}

	if carries != nil {
		table.Indexes, table.Uniques = carries.indexes, append(table.Uniques, carries.uniques...)
	}

	table.Beyond = marked(tableFindings(found, holds, carries))

	return table
}

// tableFindings lists what this table carries that no operation can express.
func tableFindings(found relation, holds *constrained, carries *indexed) []string {
	var findings []string

	if found.kind == relkindPartitioned {
		findings = append(findings, "PostgreSQL records it as a partitioned table, which no "+
			"operation can create")
	}

	if found.partition {
		findings = append(findings, "PostgreSQL records it as a partition of another table, which "+
			"no operation can create")
	}

	if holds != nil {
		findings = append(findings, holds.beyond...)
	}

	if carries != nil {
		findings = append(findings, carries.beyond...)
	}

	return findings
}

// marked returns the one marker a set of findings makes, and nothing at all where there are none.
func marked(findings []string) *schema.Unrepresented {
	if len(findings) == 0 {
		return nil
	}

	return &schema.Unrepresented{Detail: strings.Join(findings, "; ")}
}

// readRelations lists the tables and views this namespace holds, in the order names sort.
func (c *pgConn) readRelations(ctx context.Context) ([]relation, error) {
	rows, err := c.probe(ctx, relationQuery)
	if err != nil {
		return nil, err
	}

	var found []relation

	for rows.Next() {
		var one relation

		if err := rows.Scan(&one.kind, &one.name, &one.definition, &one.partition,
			&one.comment); err != nil {
			return nil, c.failedProbe("the relations", err)
		}

		found = append(found, one)
	}

	return found, c.finished(rows, "the relations")
}

// readColumns reads every base table's columns, keyed on the table that holds them.
func (c *pgConn) readColumns(ctx context.Context) (map[string][]schema.Column, error) {
	rows, err := c.probe(ctx, columnQuery)
	if err != nil {
		return nil, err
	}

	held := make(map[string][]schema.Column)

	for rows.Next() {
		var (
			table, name, native, recorded, generated, identity, collation, comment string
			notNull                                                                bool
			enumLabels                                                             []string
			seq                                                                    identitySequence
		)

		if err := rows.Scan(&table, &name, &native, &notNull, &recorded, &generated, &identity,
			&collation, &comment, &enumLabels, &seq.start, &seq.increment, &seq.min, &seq.max,
			&seq.cache, &seq.cycle); err != nil {
			return nil, c.failedProbe("the columns", err)
		}

		column, err := columnOf(name, native, recorded, generated, identity, collation, !notNull,
			enumLabels, seq)
		if err != nil {
			return nil, err
		}

		column.Comment = comment
		held[table] = append(held[table], column)
	}

	return held, c.finished(rows, "the columns")
}

// identitySequence is the options of the sequence an identity column owns, each nil for a column that owns none.
type identitySequence struct {
	start, increment, min, max, cache *int64
	cycle                             *bool
}

// columnOf reads one catalog row back as a column, marking what no operation can express.
func columnOf(name, native, recorded, generated, identity, collation string,
	nullable bool, enumLabels []string, seq identitySequence,
) (schema.Column, error) {
	typed, enumFinding, err := columnTypeOf(native, enumLabels)
	if err != nil {
		return schema.Column{}, fmt.Errorf("%w: column %q: %w", ErrIntrospect, name, err)
	}

	column := schema.Column{Name: name, Type: typed, Nullable: nullable}

	if generated == generatedStored {
		column.Generated = &schema.Generated{Expression: recorded, Stored: true}
		column.Beyond = marked(appendFinding(columnFindings("", generated, collation), enumFinding))

		return column, nil
	}

	column.Identity = identityOf(identity)
	column.Default = columnDefault(recorded)

	logical, _ := typed.Logical()
	findings := appendFinding(columnFindings(recorded, generated, collation), enumFinding)
	findings = appendFinding(findings, identitySequenceFinding(logical.Kind(), seq))
	column.Beyond = marked(findings)

	return column, nil
}

// identitySequenceFinding reports an identity whose owned sequence carries options no GENERATED ... AS IDENTITY would create by default.
func identitySequenceFinding(kind schema.Kind, seq identitySequence) string {
	if seq.start == nil {
		return ""
	}

	differences := nonDefaultSequenceOptions(kind, seq)
	if len(differences) == 0 {
		return ""
	}

	return "its identity counts with non-default sequence options (" + strings.Join(differences, ", ") +
		"), which no operation can carry"
}

// nonDefaultSequenceOptions names each sequence option of an identity that differs from what a default identity creates for its integer width.
func nonDefaultSequenceOptions(kind schema.Kind, seq identitySequence) []string {
	var differences []string

	if *seq.start != 1 {
		differences = append(differences, "start "+strconv.FormatInt(*seq.start, 10))
	}

	if *seq.increment != 1 {
		differences = append(differences, "increment "+strconv.FormatInt(*seq.increment, 10))
	}

	if *seq.min != 1 {
		differences = append(differences, "minimum "+strconv.FormatInt(*seq.min, 10))
	}

	if *seq.max != identityMax(kind) {
		differences = append(differences, "maximum "+strconv.FormatInt(*seq.max, 10))
	}

	if *seq.cache != 1 {
		differences = append(differences, "cache "+strconv.FormatInt(*seq.cache, 10))
	}

	if *seq.cycle {
		differences = append(differences, "cycle")
	}

	return differences
}

// identityMax is the maximum a default identity sequence counts to, the top of the column's integer width.
func identityMax(kind schema.Kind) int64 {
	switch kind {
	case schema.KindInt16:
		return math.MaxInt16
	case schema.KindInt32:
		return math.MaxInt32
	default:
		return math.MaxInt64
	}
}

// The attidentity PostgreSQL records for a column that numbers itself, by default or always, empty otherwise.
const (
	attidentityByDefault = "d"
	attidentityAlways    = "a"
)

// identityOf reads a column's attidentity back as how it numbers itself, empty where it does not.
func identityOf(attidentity string) schema.Identity {
	switch attidentity {
	case attidentityByDefault:
		return schema.IdentityByDefault
	case attidentityAlways:
		return schema.IdentityAlways
	default:
		return ""
	}
}

// columnTypeOf reads a column's type back, an enum from its labels and everything else from its spelling.
func columnTypeOf(native string, enumLabels []string) (schema.ColumnType, string, error) {
	if enumLabels == nil {
		typed, err := columnType(native)

		return typed, "", err
	}

	enum, err := schema.Enum(enumLabels...)
	if err != nil {
		typed, uErr := schema.UnknownType(native)

		return typed, "its type is an enum whose labels fall outside the operation grammar (" +
			err.Error() + "), which no operation can carry", uErr
	}

	typed, err := schema.ExactType(enum, native)

	return typed, "", err
}

// appendFinding adds one finding to a list when it says something, and returns the list unchanged otherwise.
func appendFinding(findings []string, finding string) []string {
	if finding == "" {
		return findings
	}

	return append(findings, finding)
}

// generatedStored is the attgenerated PostgreSQL records for a column kept with the row, which is the one it has.
const generatedStored = "s"

// columnFindings lists what one column carries that no operation can express.
func columnFindings(recorded, generated, collation string) []string {
	var findings []string

	if strings.TrimSpace(generated) != "" && generated != generatedStored {
		findings = append(findings, "PostgreSQL records it as a generated column, which no "+
			"operation can create -- the catalog reports it as an ordinary column with a default")
	}

	if collation != "" {
		findings = append(findings, "it declares the collation "+collation+
			", which no operation can carry")
	}

	if strings.HasPrefix(recorded, "nextval(") {
		findings = append(findings, "its default draws from a sequence, which no operation can "+
			"create -- a serial column is this shape")
	}

	return findings
}

// probe runs one of this file's reads, inside this session's transaction when it has one open.
func (c *pgConn) probe(ctx context.Context, query string) (pgx.Rows, error) {
	rows, err := c.runner().Query(ctx, query, c.owned()...)
	if err != nil {
		return nil, c.failedProbe("the catalog", err)
	}

	return rows, nil
}

// finished reports a read that ended in a failure rather than at the end of its rows.
func (c *pgConn) finished(rows pgx.Rows, what string) error {
	rows.Close()

	if err := rows.Err(); err != nil {
		return c.failedProbe(what, err)
	}

	return nil
}

// failedProbe names what this driver was reading when the server stopped answering.
func (c *pgConn) failedProbe(what string, err error) error {
	return fmt.Errorf("%w: reading %s: %w", ErrIntrospect, what, err)
}

// owned is every table migr keeps for this session's migrations and seeds, which Introspect never reports.
func (c *pgConn) owned() []any {
	var names []any
	for _, name := range slices.Concat(history.Owned(c.history.table), history.Owned(c.seeds.table)) {
		names = append(names, name)
	}

	return names
}

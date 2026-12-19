package source

import "github.com/tosunlab/migr/internal/ir"

// chainOf returns the calls one operation is written as, or why no source expresses it.
func chainOf(op ir.Operation) (Chain, error) {
	switch o := op.(type) {
	case ir.CreateTable:
		return createTable(o), nil
	case ir.DropTable:
		return dropTable(o), nil
	case ir.RenameTable:
		return table(o.From, call("RenameTo", Name(o.To))), nil
	case ir.AddColumn:
		return addColumn(o), nil
	case ir.DropColumn:
		return dropColumn(o), nil
	case ir.RenameColumn:
		return table(o.Table, call("RenameColumn", Name(o.From), Name(o.To))), nil
	case ir.AlterColumn:
		return alterColumn(o), nil
	case ir.AddIndex:
		return addIndex(o), nil
	case ir.DropIndex:
		return dropIndex(o), nil
	case ir.AddUnique:
		return table(o.Table, call("AddUnique", Name(o.Name), Names(o.Columns))), nil
	case ir.DropUnique:
		return dropped(o.Table, "DropUnique", o.Name, ShapeColumnsDef, columnsDef(o.From)), nil
	case ir.AddCheck:
		return table(o.Table, call("AddCheck", Name(o.Name), Literal(o.Expression))), nil
	case ir.DropCheck:
		return dropped(o.Table, "DropCheck", o.Name, ShapeCheckDef, checkDef(o.From)), nil
	case ir.AddPrimaryKey:
		return table(o.Table, call("AddPrimaryKey", Name(o.Name), Names(o.Columns))), nil
	case ir.DropPrimaryKey:
		return dropped(o.Table, "DropPrimaryKey", o.Name, ShapeColumnsDef,
			columnsDef(o.From)), nil
	case ir.AddForeignKey:
		return addForeignKey(o), nil
	case ir.DropForeignKey:
		return dropped(o.Table, "DropForeignKey", o.Name, ShapeForeignKeyDef,
			foreignKeyDef(o.From)), nil
	case ir.CreateView:
		return createView(o), nil
	case ir.DropView:
		return dropView(o), nil
	case ir.SetComment:
		return setComment(o), nil
	case ir.CreateSequence:
		return createSequence(o), nil
	case ir.DropSequence:
		return dropSequence(o), nil
	case ir.AlterSequence:
		return alterSequence(o), nil
	case ir.CreateExtension:
		return createExtension(o), nil
	case ir.DropExtension:
		return dropExtension(o), nil
	case ir.Raw:
		return Chain{}, ErrNotRenderable
	case ir.DataCopy, ir.DataBackfill, ir.DataTransform:
		return Chain{}, ErrNotRenderable
	default:
		return Chain{}, ErrNotRenderable
	}
}

// createTable writes a new table, whose key is stated inline rather than as an operation.
func createTable(op ir.CreateTable) Chain {
	links := make([]Call, 0, len(op.Columns)+3)

	if op.Comment != nil {
		links = append(links, call("Commented", Literal(*op.Comment)))
	}

	for _, column := range op.Columns {
		links = append(links, columnLinks(column)...)
	}

	if len(op.PrimaryKey) > 0 {
		links = append(links, call("PrimaryKey", Names(op.PrimaryKey)))
	}

	return Chain{Root: Call{Method: "CreateTable", Args: []Arg{Name(op.Table)}}, Links: links}
}

// A column is NOT NULL unless the chain says otherwise and a default is a link of its own, which is
// docs/ir.md §7.2's two conventions written the way an author writes them. So a nullable column
// renders Null and a NOT NULL one renders nothing, which is what keeps a generated migration
// readable as the migration a person would have written.

// columnLinks writes one column of a new table, with the qualifiers it needs and no others.
func columnLinks(column ir.Column) []Call {
	links := []Call{call("Column", Name(column.Name), Logical(column.Type))}

	if column.Nullable {
		links = append(links, call("Null"))
	}

	if column.Default != nil {
		links = append(links, call("Default", defaultArg(column.Default)))
	}

	if column.Comment != nil {
		links = append(links, call("Commented", Literal(*column.Comment)))
	}

	if column.Generated != nil {
		links = append(links, generatedCall(column.Generated))
	}

	if column.Identity != "" {
		links = append(links, identityCall(column.Identity))
	}

	return links
}

// generatedCall names the chain call a generated column is: stored or virtual, over its expression.
func generatedCall(generated *ir.Generated) Call {
	if generated.Storage == ir.StorageVirtual {
		return call("GeneratedVirtual", Literal(generated.Expression))
	}

	return call("GeneratedStored", Literal(generated.Expression))
}

// identityCall names the chain call an identity column is: always, or by_default, over no argument.
func identityCall(identity ir.Identity) Call {
	if identity == ir.IdentityAlways {
		return call("IdentityAlways")
	}

	return call("Identity")
}

// dropTable writes a table's removal, recording the definition its own inverse rebuilds it from.
func dropTable(op ir.DropTable) Chain {
	return table(op.Table, recorded([]Call{call("Drop")},
		ShapeTableDef, tableDefFields(op.From), op.From != nil)...)
}

// addColumn writes one column onto an existing table, with the qualifiers it needs.
func addColumn(op ir.AddColumn) Chain {
	links := []Call{call("AddColumn", Name(op.Column.Name), Logical(op.Column.Type))}

	if op.Column.Nullable {
		links = append(links, call("Null"))
	}

	if op.Column.Default != nil {
		links = append(links, call("Default", defaultArg(op.Column.Default)))
	}

	if op.Column.Comment != nil {
		links = append(links, call("Commented", Literal(*op.Column.Comment)))
	}

	if op.Column.Generated != nil {
		links = append(links, generatedCall(op.Column.Generated))
	}

	if op.Column.Identity != "" {
		links = append(links, identityCall(op.Column.Identity))
	}

	return table(op.Table, links...)
}

// dropColumn writes one column off a table, recording what it was.
func dropColumn(op ir.DropColumn) Chain {
	links := recorded([]Call{call("DropColumn", Name(op.Column))},
		ShapeColumn, columnFields(*nonNilColumn(op.From)), op.From != nil)

	return table(op.Table, links...)
}

// nonNilColumn returns a recorded column, and an empty one where nothing was recorded.
func nonNilColumn(held *ir.Column) *ir.Column {
	if held == nil {
		return &ir.Column{}
	}

	return held
}

// An alteration states each prior attribute as a call of its own -- WasType, WasNullable,
// WasDefault, WasNoDefault -- rather than as one recorded payload, because that is the shape both
// SDKs give it: the state is a delta and an author sets the halves they are changing.

// alterColumn writes what changes about one column, and records what each of those was.
func alterColumn(op ir.AlterColumn) Chain {
	links := []Call{call("AlterColumn", Name(op.Column))}

	if op.Type != nil {
		links = append(links, call("Type", Logical(*op.Type)))
	}

	if op.Nullable != nil {
		links = append(links, nullability(*op.Nullable))
	}

	if op.Default != nil {
		links = append(links, call("Default", defaultArg(op.Default)))
	}

	if op.DropDefault {
		links = append(links, call("DropDefault"))
	}

	return table(op.Table, append(links, priorState(op.From)...)...)
}

// priorState writes what an alteration recorded about the column before it, one call per attribute.
func priorState(held *ir.ColumnState) []Call {
	if held == nil || held.Empty() {
		return nil
	}

	var links []Call

	if held.Type != nil {
		links = append(links, call("WasType", Logical(*held.Type)))
	}

	if held.Nullable != nil {
		links = append(links, call("WasNullable", Flag(*held.Nullable)))
	}

	if held.Default != nil {
		links = append(links, call("WasDefault", defaultArg(held.Default)))
	}

	if held.NoDefault {
		links = append(links, call("WasNoDefault"))
	}

	return links
}

// nullability names the call that states what a column is to accept, there being one call per answer.
func nullability(nullable bool) Call {
	if nullable {
		return call("Null")
	}

	return call("NotNull")
}

// An index over plain columns is AddIndex; one with an expression in its key is AddIndexOn, each
// part a Key or an Expr. Where and Unique qualify both, and a drop records the whole definition.

// addIndex writes an index, over columns or over key parts, with the predicate and uniqueness it states.
func addIndex(op ir.AddIndex) Chain {
	links := []Call{indexHead(op)}

	if op.Where != "" {
		links = append(links, call("Where", Literal(op.Where)))
	}

	if op.Unique {
		links = append(links, call("Unique"))
	}

	return table(op.Table, links...)
}

// indexHead names AddIndex over columns, or AddIndexOn over the key parts an expression index has.
func indexHead(op ir.AddIndex) Call {
	if len(op.Keys) == 0 {
		return call("AddIndex", Name(op.Name), Names(op.Columns))
	}

	args := []Arg{Name(op.Name)}
	for _, key := range op.Keys {
		args = append(args, Record{Shape: ShapeIndexKey, Fields: indexKeyFields(key)})
	}

	return Call{Method: "AddIndexOn", Args: args}
}

// indexKeyFields writes one key part as the one field it carries: a column, or an expression.
func indexKeyFields(key ir.IndexKey) []Field {
	if key.Expression != "" {
		return []Field{{Member: "Expression", Value: Literal(key.Expression)}}
	}

	return []Field{{Member: "Column", Value: Name(key.Column)}}
}

// dropIndex writes an index's removal, recording plain columns as older migrations did, or a whole IndexDef.
func dropIndex(op ir.DropIndex) Chain {
	if indexFromExtended(op.From) {
		return table(op.Table, recorded([]Call{call("DropIndex", Name(op.Name))},
			ShapeIndexDef, indexDefFields(op.From), true)...)
	}

	var held *ir.ColumnsDef
	if op.From != nil {
		held = &ir.ColumnsDef{Columns: op.From.Columns}
	}

	return dropped(op.Table, "DropIndex", op.Name, ShapeColumnsDef, columnsDef(held))
}

// indexFromExtended reports whether a recorded index uses keys, where or unique, which irVersion 4 added.
func indexFromExtended(held *ir.IndexDef) bool {
	return held != nil && (len(held.Keys) > 0 || held.Where != "" || held.Unique)
}

// indexDefFields writes a recorded index definition as its fields, each omitted when it carries none.
func indexDefFields(held *ir.IndexDef) []Field {
	if held == nil {
		return nil
	}

	var fields []Field

	if len(held.Columns) > 0 {
		fields = append(fields, Field{Member: "Columns", Value: Names(held.Columns)})
	}

	if len(held.Keys) > 0 {
		keys := make(List, 0, len(held.Keys))
		for _, key := range held.Keys {
			keys = append(keys, Record{Shape: ShapeIndexKey, Fields: indexKeyFields(key)})
		}

		fields = append(fields, Field{Member: "Keys", Value: keys})
	}

	if held.Where != "" {
		fields = append(fields, Field{Member: "Where", Value: Literal(held.Where)})
	}

	if held.Unique {
		fields = append(fields, Field{Member: "Unique", Value: Flag(true)})
	}

	return fields
}

// addForeignKey writes a reference, with the two referential actions it states.
func addForeignKey(op ir.AddForeignKey) Chain {
	links := []Call{call("AddForeignKey", Name(op.Name), Names(op.Columns),
		Name(op.ReferencesTable), Names(op.ReferencesColumns))}

	if op.OnDelete != "" {
		links = append(links, call("OnDelete", Action(op.OnDelete)))
	}

	if op.OnUpdate != "" {
		links = append(links, call("OnUpdate", Action(op.OnUpdate)))
	}

	return table(op.Table, links...)
}

// dropped writes an operation that removes a named constraint, recording what it was.
func dropped(name, method, constraint string, shape Shape, fields []Field) Chain {
	return table(name, recorded([]Call{call(method, Name(constraint))},
		shape, fields, fields != nil)...)
}

// A view records its prior body as a bare query rather than as a payload, both SDKs spelling that
// Was(query) -- the one recorded state that is a string and not a struct.

// createView writes a view, saying whether it replaces one and recording the body it replaced.
func createView(op ir.CreateView) Chain {
	method := "Create"
	if op.OrReplace {
		method = "Replace"
	}

	return view(op.View, append([]Call{call(method, Literal(op.Query))},
		priorQuery(op.From)...)...)
}

// dropView writes a view's removal, recording the query its own inverse rebuilds it from.
func dropView(op ir.DropView) Chain {
	return view(op.View, append([]Call{call("Drop")}, priorQuery(op.From)...)...)
}

// view starts a chain from a view, which is the one object that is not a table.
func view(name string, links ...Call) Chain {
	return Chain{Root: Call{Method: "View", Args: []Arg{Name(name)}}, Links: links}
}

// priorQuery writes a recorded view body, which is a query rather than a payload.
func priorQuery(held *ir.ViewDef) []Call {
	if held == nil {
		return nil
	}

	return []Call{call("Was", Literal(held.Query))}
}

// A comment is set or removed by one of four calls, and the one it replaced is a bare string, an
// absence stated by WasNone, or nothing -- the same shape both SDKs give it.

// setComment writes a comment being set or removed, and records the one it replaced.
func setComment(op ir.SetComment) Chain {
	return table(op.Table, append(commentCall(op), priorComment(op.From)...)...)
}

// commentCall names the method one set_comment is: with or without text, over a column or the table.
func commentCall(op ir.SetComment) []Call {
	switch {
	case op.Column != "" && op.Comment != nil:
		return []Call{call("CommentColumn", Name(op.Column), Literal(*op.Comment))}
	case op.Column != "":
		return []Call{call("UncommentColumn", Name(op.Column))}
	case op.Comment != nil:
		return []Call{call("Comment", Literal(*op.Comment))}
	default:
		return []Call{call("Uncomment")}
	}
}

// priorComment writes the comment a set_comment recorded: a string, an absence, or nothing.
func priorComment(held *ir.CommentDef) []Call {
	if held == nil {
		return nil
	}

	if held.Comment == nil {
		return []Call{call("WasNone")}
	}

	return []Call{call("Was", Literal(*held.Comment))}
}

// A sequence is created, altered or dropped off its own name rather than a table's, and the prior
// definition a drop or alter records is one payload both SDKs spell Was -- the shape a drop's from
// and an alter's from share.

// createSequence writes a sequence being created, stating how it counts inline.
func createSequence(op ir.CreateSequence) Chain {
	return sequence(op.Sequence, call("Create", sequenceDef(&op.SequenceDef)))
}

// dropSequence writes a sequence's removal, recording how it counted so its inverse rebuilds it.
func dropSequence(op ir.DropSequence) Chain {
	return sequence(op.Sequence, recorded([]Call{call("Drop")},
		ShapeSequenceDef, sequenceDefFields(op.From), op.From != nil)...)
}

// alterSequence writes a sequence being restated, recording in full how it counted before.
func alterSequence(op ir.AlterSequence) Chain {
	return sequence(op.Sequence, recorded([]Call{call("Alter", sequenceDef(&op.Set))},
		ShapeSequenceDef, sequenceDefFields(op.From), op.From != nil)...)
}

// sequence starts a chain from a stand-alone sequence, which belongs to no table.
func sequence(name string, links ...Call) Chain {
	return Chain{Root: Call{Method: "Sequence", Args: []Arg{Name(name)}}, Links: links}
}

// sequenceDef writes a sequence definition as the payload a create states and an alter sets.
func sequenceDef(held *ir.SequenceDef) Record {
	return Record{Shape: ShapeSequenceDef, Fields: sequenceDefFields(held)}
}

// sequenceDefFields writes how a sequence counts as its fields, each omitted where it takes its default.
func sequenceDefFields(held *ir.SequenceDef) []Field {
	if held == nil {
		return nil
	}

	fields := attributeFields(held)

	if held.Cycle {
		fields = append(fields, Field{Member: "Cycle", Value: Flag(true)})
	}

	return fields
}

// An extension is created at the server's default or at a stated version, and the version a drop
// records is a bare string, the server's default stated by WasDefault, or nothing -- the shape both
// SDKs give it.

// createExtension writes an extension being installed, stating its version only when one is stated.
func createExtension(op ir.CreateExtension) Chain {
	if op.Version == nil {
		return extension(op.Extension, call("Create"))
	}

	return extension(op.Extension, call("CreateVersion", Name(*op.Version)))
}

// dropExtension writes an extension's removal, recording the version so its inverse reinstalls it.
func dropExtension(op ir.DropExtension) Chain {
	return extension(op.Extension, append([]Call{call("Drop")}, priorVersion(op.From)...)...)
}

// extension starts a chain from a database extension, which belongs to no table.
func extension(name string, links ...Call) Chain {
	return Chain{Root: Call{Method: "Extension", Args: []Arg{Name(name)}}, Links: links}
}

// priorVersion writes the version a drop_extension recorded: a string, the server's default, or nothing.
func priorVersion(held *ir.ExtensionDef) []Call {
	if held == nil {
		return nil
	}

	if held.Version == nil {
		return []Call{call("WasDefault")}
	}

	return []Call{call("Was", Name(*held.Version))}
}

// attributeFields writes the five int64 attributes a sequence states, each omitted where it has none.
func attributeFields(held *ir.SequenceDef) []Field {
	var fields []Field

	for _, attribute := range []struct {
		member string
		value  *int64
	}{
		{"Start", held.Start},
		{"Increment", held.Increment},
		{"Min", held.Min},
		{"Max", held.Max},
		{"Cache", held.Cache},
	} {
		if attribute.value != nil {
			fields = append(fields, Field{Member: attribute.member, Value: Int(*attribute.value)})
		}
	}

	return fields
}

// defaultArg writes a default as the one of the two things it is: a literal, or a neutral function.
func defaultArg(held *ir.Default) Arg {
	if held.Literal != nil {
		return Record{Shape: ShapeDefault,
			Fields: []Field{{Member: "Literal", Value: Literal(*held.Literal)}}}
	}

	return Record{Shape: ShapeDefault,
		Fields: []Field{{Member: "Function", Value: Function(held.Function)}}}
}

// columnFields writes one column as the fields a recorded column holds.
func columnFields(column ir.Column) []Field {
	fields := []Field{
		{Member: "Name", Value: Name(column.Name)},
		{Member: "Type", Value: Logical(column.Type)},
	}

	if column.Nullable {
		fields = append(fields, Field{Member: "Nullable", Value: Flag(true)})
	}

	if column.Default != nil {
		fields = append(fields, Field{Member: "Default", Value: defaultArg(column.Default)})
	}

	if column.Comment != nil {
		fields = append(fields, Field{Member: "Comment", Value: Comment(*column.Comment)})
	}

	if column.Generated != nil {
		fields = append(fields, Field{Member: "Generated", Value: generatedRecord(column.Generated)})
	}

	if column.Identity != "" {
		fields = append(fields, Field{Member: "Identity", Value: Literal(string(column.Identity))})
	}

	return fields
}

// generatedRecord writes a recorded generation as its expression and its storage.
func generatedRecord(generated *ir.Generated) Record {
	return Record{Shape: ShapeGenerated, Fields: []Field{
		{Member: "Expression", Value: Literal(generated.Expression)},
		{Member: "Storage", Value: Literal(string(generated.Storage))},
	}}
}

// tableDefFields writes a recorded table definition as its fields, which is its columns and its key.
func tableDefFields(held *ir.TableDef) []Field {
	if held == nil {
		return nil
	}

	columns := make(List, 0, len(held.Columns))
	for _, column := range held.Columns {
		columns = append(columns, Record{Shape: ShapeColumn, Fields: columnFields(column)})
	}

	fields := []Field{{Member: "Columns", Value: columns}}

	if len(held.PrimaryKey) > 0 {
		fields = append(fields, Field{Member: "PrimaryKey", Value: Names(held.PrimaryKey)})
	}

	if held.Comment != nil {
		fields = append(fields, Field{Member: "Comment", Value: Comment(*held.Comment)})
	}

	return fields
}

// columnsDef writes a recorded column list as its one field.
func columnsDef(held *ir.ColumnsDef) []Field {
	if held == nil {
		return nil
	}

	return []Field{{Member: "Columns", Value: Names(held.Columns)}}
}

// checkDef writes a recorded check expression as its one field.
func checkDef(held *ir.CheckDef) []Field {
	if held == nil {
		return nil
	}

	return []Field{{Member: "Expression", Value: Literal(held.Expression)}}
}

// foreignKeyDef writes a recorded foreign key as its fields, both referential actions included.
func foreignKeyDef(held *ir.ForeignKeyDef) []Field {
	if held == nil {
		return nil
	}

	fields := []Field{
		{Member: "Columns", Value: Names(held.Columns)},
		{Member: "ReferencesTable", Value: Name(held.ReferencesTable)},
		{Member: "ReferencesColumns", Value: Names(held.ReferencesColumns)},
	}

	if held.OnDelete != "" {
		fields = append(fields, Field{Member: "OnDelete", Value: Action(held.OnDelete)})
	}

	if held.OnUpdate != "" {
		fields = append(fields, Field{Member: "OnUpdate", Value: Action(held.OnUpdate)})
	}

	return fields
}

// viewDefFields is unused by the chain and kept out: both SDKs record a view's prior body as a bare
// query, which priorQuery writes.

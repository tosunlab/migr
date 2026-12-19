package python

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/migration"
	"github.com/tosunlab/migr/internal/schema"
	"github.com/tosunlab/migr/internal/source"
)

// The same chains the other writers render, spelled the way this package's SDK spells them: the
// methods recase to snake_case, the type constructors hang off t, a default is literal(...) or
// call(...), a recorded payload is one of the dataclasses migr.define and migr.column declare, and a
// chain is a plain call rather than an awaited one. Every name a rendered migration leans on is
// collected as it is written, so the one import line names exactly what the file uses.

// A Python migration is a module defining up, so nothing here needs a unique identifier the way the
// Go writer does -- which is the module system replacing the registry showing up one more time.

// Render writes one migration's operations as the whole Python file that carries them.
func Render(m migration.Migration, ops ir.Operations, replaces []string) (string, error) {
	w := &writer{used: map[string]bool{}}

	body, err := w.statements(ops)
	if err != nil {
		return "", err
	}

	blocks := []string{fmt.Sprintf(docstring, m.Name)}

	if line := w.importLine(); line != "" {
		blocks = append(blocks, line)
	}

	if member := replacesMember(replaces); member != "" {
		blocks = append(blocks, member)
	}

	blocks = append(blocks, "def up(s):\n"+body)

	return strings.TrimRight(strings.Join(blocks, "\n\n\n"), "\n") + "\n", nil
}

// writer renders one migration, collecting every migr name it leans on so the import line is exact.
type writer struct {
	// used is the set of names from migr the rendered file imports, filled in as it is written.
	used map[string]bool
}

// use records one name the rendered file leans on, which the import line then names.
func (w *writer) use(name string) {
	w.used[name] = true
}

// importLine names every migr symbol the file uses, sorted, or nothing when it uses none.
func (w *writer) importLine() string {
	if len(w.used) == 0 {
		return ""
	}

	names := make([]string, 0, len(w.used))
	for name := range w.used {
		names = append(names, name)
	}

	sort.Strings(names)

	return "from migr import " + strings.Join(names, ", ")
}

// docstring opens the file a diff writes, which carries its name and the reason there is no down.
const docstring = `"""What migr diff found between the database and the migrations (%s). Read what it does before
running it.

There is deliberately no down: every operation here records what it replaced, so migr derives the
inverse from what up emits. Writing one by hand is still allowed and is always preferred.
"""`

// replacesMember renders the squash declaration as a module-level name, empty where none is declared.
func replacesMember(replaces []string) string {
	if len(replaces) == 0 {
		return ""
	}

	versions := make([]string, len(replaces))
	for i, v := range replaces {
		versions[i] = quoted(v)
	}

	return fmt.Sprintf("replaces = [%s]", strings.Join(versions, ", "))
}

// statements renders the operations as the body of an up, which is what the file is built around.
func (w *writer) statements(ops ir.Operations) (string, error) {
	chains, err := source.Chains(ops)
	if err != nil {
		return "", err
	}

	var body strings.Builder

	for i, chain := range chains {
		if i > 0 {
			body.WriteString("\n")
		}

		statement, err := w.render(chain)
		if err != nil {
			return "", err
		}

		body.WriteString(statement)
	}

	return body.String(), nil
}

// render writes one chain as the parenthesized statement it is, so the dotted calls span lines.
func (w *writer) render(chain source.Chain) (string, error) {
	links, err := w.written(chain)
	if err != nil {
		return "", err
	}

	return "    (\n        s." + links + "\n        .apply()\n    )\n", nil
}

// written renders a chain's root and its links as the dotted call sequence they are.
func (w *writer) written(chain source.Chain) (string, error) {
	var body strings.Builder

	for i, one := range append([]source.Call{chain.Root}, chain.Links...) {
		rendered, err := w.call(one)
		if err != nil {
			return "", err
		}

		switch {
		case i == 0:
			body.WriteString(rendered)
		case qualifier(one.Method):
			body.WriteString("." + rendered)
		default:
			body.WriteString("\n        ." + rendered)
		}
	}

	return body.String(), nil
}

// qualifier reports a call that says more about the one before it rather than doing its own thing.
func qualifier(method string) bool {
	switch method {
	case "Null", "NotNull", "Default", "DropDefault", "Type", "Commented", "Where", "Unique",
		"GeneratedStored", "GeneratedVirtual", "Identity", "IdentityAlways":
		return true
	default:
		return false
	}
}

// call renders one method call, recased and with its arguments written out.
func (w *writer) call(one source.Call) (string, error) {
	args := make([]string, 0, len(one.Args))

	for _, arg := range one.Args {
		rendered, err := w.argument(arg, variadic(one.Method))
		if err != nil {
			return "", err
		}

		args = append(args, rendered)
	}

	return snake(one.Method) + "(" + strings.Join(args, ", ") + ")", nil
}

// variadic reports whether a call takes its column list spread rather than as a list.
func variadic(method string) bool {
	switch method {
	case "AddIndex", "AddUnique", "AddPrimaryKey", "PrimaryKey":
		return true
	default:
		return false
	}
}

// argument renders one argument of a call, in the Python the SDK's own signature takes.
func (w *writer) argument(arg source.Arg, spread bool) (string, error) {
	switch held := arg.(type) {
	case source.Name:
		return quoted(string(held)), nil
	case source.Literal:
		return quoted(string(held)), nil
	case source.Comment:
		return quoted(string(held)), nil
	case source.Int:
		return strconv.FormatInt(int64(held), 10), nil
	case source.Names:
		return names(held, spread), nil
	case source.Logical:
		w.use("t")

		return source.Type(schema.Type(held), spelling)
	case source.Function:
		return quoted(string(held)), nil
	case source.Action:
		return quoted(string(held)), nil
	case source.Flag:
		return capitalized(bool(held)), nil
	case source.Record:
		return w.record(held)
	case source.List:
		return w.list(held)
	default:
		return "", fmt.Errorf("nothing here writes a %T", arg)
	}
}

// capitalized renders a boolean as the Python keyword it is, which is neither Go's nor JSON's.
func capitalized(value bool) string {
	if value {
		return "True"
	}

	return "False"
}

// names renders a column list, spread for a variadic call and as a list literal otherwise.
func names(held source.Names, spread bool) string {
	written := make([]string, 0, len(held))
	for _, one := range held {
		written = append(written, quoted(one))
	}

	if spread {
		return strings.Join(written, ", ")
	}

	return "[" + strings.Join(written, ", ") + "]"
}

// constructors names the dataclass each recorded-state payload is, which a was call takes by value.
var constructors = map[source.Shape]string{
	source.ShapeColumn:        "Column",
	source.ShapeTableDef:      "TableDef",
	source.ShapeColumnsDef:    "ColumnsDef",
	source.ShapeCheckDef:      "CheckDef",
	source.ShapeForeignKeyDef: "ForeignKeyDef",
	source.ShapeIndexKey:      "IndexKey",
	source.ShapeIndexDef:      "IndexDef",
	source.ShapeGenerated:     "Generated",
	source.ShapeSequenceDef:   "SequenceDef",
}

// A default is literal(...) or call(...) rather than a dataclass, which is the one payload the SDK
// gives its own helpers for -- so a rendered migration spells it the way an author would.

// record renders one of the payload shapes as the dataclass or helper the SDK accepts for it.
func (w *writer) record(held source.Record) (string, error) {
	if held.Shape == source.ShapeDefault {
		return w.defaultValue(held)
	}

	name, known := constructors[held.Shape]
	if !known {
		return "", fmt.Errorf("nothing here writes the %s payload", held.Shape)
	}

	w.use(name)

	fields := make([]string, 0, len(held.Fields))

	for _, field := range held.Fields {
		rendered, err := w.argument(field.Value, false)
		if err != nil {
			return "", err
		}

		fields = append(fields, snake(field.Member)+"="+rendered)
	}

	return name + "(" + strings.Join(fields, ", ") + ")", nil
}

// defaultValue renders a column default as literal(...) or call(...), the two it is ever one of.
func (w *writer) defaultValue(held source.Record) (string, error) {
	field := held.Fields[0]

	rendered, err := w.argument(field.Value, false)
	if err != nil {
		return "", err
	}

	if field.Member == "Literal" {
		w.use("literal")

		return "literal(" + rendered + ")", nil
	}

	w.use("call")

	return "call(" + rendered + ")", nil
}

// list renders a sequence of records as the list a recorded table definition holds.
func (w *writer) list(held source.List) (string, error) {
	if len(held) == 0 {
		return "[]", nil
	}

	written := make([]string, 0, len(held))

	for _, one := range held {
		rendered, err := w.record(one)
		if err != nil {
			return "", err
		}

		written = append(written, "\n            "+rendered)
	}

	return "[" + strings.Join(written, ",") + ",\n        ]", nil
}

// quoted renders a string as a Python literal, which JSON's own escaping is a subset of.
func quoted(held string) string {
	encoded, err := json.Marshal(held)
	if err != nil {
		return strconv.Quote(held)
	}

	return string(encoded)
}

// A method and a payload key both recase to snake_case here, which is the whole of the spelling
// difference between this SDK's surface and the wire: create_table is the method and references_table
// is the key docs/ir.md names, and this SDK writes both as the lower-case words they are.

// snake recases a neutral method or member name as this SDK's snake_case spelling of it.
func snake(held string) string {
	var written strings.Builder

	for i := range len(held) {
		if isUpper(held[i]) && i > 0 && !isUpper(held[i-1]) {
			written.WriteByte('_')
		}

		written.WriteByte(toLower(held[i]))
	}

	return written.String()
}

// toLower lowers one byte, which is all these names are made of.
func toLower(c byte) byte {
	if isUpper(c) {
		return c - 'A' + 'a'
	}

	return c
}

// isUpper reports whether a byte is an upper-case letter, which is what an initialism is made of.
func isUpper(c byte) bool {
	return c >= 'A' && c <= 'Z'
}

// spelling is how Python writes the parts of a logical type that are not the shape of it.
var spelling = source.Spelling{
	Prefix: "t.",
	Quote:  quoted,
	Names: map[schema.Kind]string{
		schema.KindString:      "string",
		schema.KindText:        "text",
		schema.KindBool:        "bool",
		schema.KindInt16:       "int16",
		schema.KindInt32:       "int32",
		schema.KindInt64:       "int64",
		schema.KindFloat32:     "float32",
		schema.KindFloat64:     "float64",
		schema.KindDecimal:     "decimal",
		schema.KindUUID:        "uuid",
		schema.KindJSON:        "json",
		schema.KindTimestamp:   "timestamp",
		schema.KindTimestampTZ: "timestamptz",
		schema.KindDate:        "date",
		schema.KindTime:        "time",
		schema.KindBinary:      "binary",
		schema.KindEnum:        "enum",
		schema.KindArray:       "array",
	},
}

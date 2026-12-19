package wire

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/tosunlab/migr/internal/capture"
	"github.com/tosunlab/migr/internal/driver"
)

// Str is one text value a driver may carry possibly non-UTF-8 bytes in; see the package doc.
type Str string

// b64Str is the object form a value takes on the wire when its bytes are not valid UTF-8.
type b64Str struct {
	B64 string `json:"b64"`
}

// MarshalJSON writes a valid-UTF-8 value as a plain string and any other as its base64 object.
func (s Str) MarshalJSON() ([]byte, error) {
	if utf8.ValidString(string(s)) {
		return json.Marshal(string(s))
	}

	return json.Marshal(b64Str{B64: base64.StdEncoding.EncodeToString([]byte(s))})
}

// UnmarshalJSON reads a plain string as itself and a base64 object as the bytes it stands for.
func (s *Str) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '"' {
		var plain string
		if err := json.Unmarshal(data, &plain); err != nil {
			return err
		}

		*s = Str(plain)

		return nil
	}

	var wrapped b64Str
	if err := json.Unmarshal(data, &wrapped); err != nil {
		return err
	}

	decoded, err := base64.StdEncoding.DecodeString(wrapped.B64)
	if err != nil {
		return fmt.Errorf("decoding a base64 value: %w", err)
	}

	*s = Str(decoded)

	return nil
}

// Strs renders a slice of values as wire strings, and nil for a nil slice.
func Strs(in []string) []Str {
	if in == nil {
		return nil
	}

	out := make([]Str, len(in))
	for i, v := range in {
		out[i] = Str(v)
	}

	return out
}

// Strings rebuilds a slice of values from wire strings, and nil for a nil slice.
func Strings(in []Str) []string {
	if in == nil {
		return nil
	}

	out := make([]string, len(in))
	for i, v := range in {
		out[i] = string(v)
	}

	return out
}

// ptrStrs renders a row of nullable values as wire strings, keeping a nil as a nil.
func ptrStrs(in []*string) []*Str {
	if in == nil {
		return nil
	}

	out := make([]*Str, len(in))

	for i, v := range in {
		if v != nil {
			s := Str(*v)
			out[i] = &s
		}
	}

	return out
}

// ptrStrings rebuilds a row of nullable values from wire strings, keeping a nil as a nil.
func ptrStrings(in []*Str) []*string {
	if in == nil {
		return nil
	}

	out := make([]*string, len(in))

	for i, v := range in {
		if v != nil {
			s := string(*v)
			out[i] = &s
		}
	}

	return out
}

// Rows is a read's result on the wire, every value carried so non-UTF-8 bytes survive.
type Rows struct {
	Columns []string `json:"Columns"`
	Values  [][]*Str `json:"Values"`
}

// RowsOf renders a read's result for the wire.
func RowsOf(r driver.Rows) Rows {
	out := Rows{Columns: r.Columns}
	if r.Values != nil {
		out.Values = make([][]*Str, len(r.Values))
		for i, row := range r.Values {
			out.Values[i] = ptrStrs(row)
		}
	}

	return out
}

// Value rebuilds a read's result from the wire.
func (r Rows) Value() driver.Rows {
	out := driver.Rows{Columns: r.Columns}
	if r.Values != nil {
		out.Values = make([][]*string, len(r.Values))
		for i, row := range r.Values {
			out.Values[i] = ptrStrings(row)
		}
	}

	return out
}

// Query is a migration's own read on the wire, its args carried so non-UTF-8 bytes survive.
type Query struct {
	SQL  string `json:"SQL"`
	Args []Str  `json:"Args"`
}

// QueryOf renders a migration's own read for the wire.
func QueryOf(q driver.Query) Query {
	return Query{SQL: q.SQL, Args: Strs(q.Args)}
}

// Value rebuilds a migration's own read from the wire.
func (q Query) Value() driver.Query {
	return driver.Query{SQL: q.SQL, Args: Strings(q.Args)}
}

// Change is one captured row change on the wire, its values carried so non-UTF-8 bytes survive.
type Change struct {
	Kind    capture.Kind `json:"Kind"`
	Table   string       `json:"Table"`
	Columns []string     `json:"Columns"`
	Row     []*Str       `json:"Row"`
	Partial bool         `json:"Partial"`
	From    *Change      `json:"From"`
}

// ChangeOf renders one captured change for the wire, its moved-from key included.
func ChangeOf(c capture.Change) Change {
	out := Change{Kind: c.Kind, Table: c.Table, Columns: c.Columns, Row: ptrStrs(c.Row), Partial: c.Partial}
	if c.From != nil {
		from := ChangeOf(*c.From)
		out.From = &from
	}

	return out
}

// Value rebuilds one captured change from the wire, its moved-from key included.
func (c Change) Value() capture.Change {
	out := capture.Change{Kind: c.Kind, Table: c.Table, Columns: c.Columns, Row: ptrStrings(c.Row), Partial: c.Partial}
	if c.From != nil {
		from := c.From.Value()
		out.From = &from
	}

	return out
}

// ChangesOf renders every captured change for the wire.
func ChangesOf(changes []capture.Change) []Change {
	if changes == nil {
		return nil
	}

	out := make([]Change, len(changes))
	for i, c := range changes {
		out[i] = ChangeOf(c)
	}

	return out
}

// ChangeValues rebuilds every captured change from the wire.
func ChangeValues(changes []Change) []capture.Change {
	if changes == nil {
		return nil
	}

	out := make([]capture.Change, len(changes))
	for i, c := range changes {
		out[i] = c.Value()
	}

	return out
}

// Batch is the changes a stream read on the wire, and where the log stands after them.
type Batch struct {
	Changes []Change         `json:"Changes"`
	Through capture.Position `json:"Through"`
	Behind  time.Duration    `json:"Behind"`
}

// BatchOf renders a stream's batch for the wire.
func BatchOf(b capture.Batch) Batch {
	return Batch{Changes: ChangesOf(b.Changes), Through: b.Through, Behind: b.Behind}
}

// Value rebuilds a stream's batch from the wire.
func (b Batch) Value() capture.Batch {
	return capture.Batch{Changes: ChangeValues(b.Changes), Through: b.Through, Behind: b.Behind}
}

// Sliced is what one chunk did on the wire, its cursor carried so non-UTF-8 key bytes survive.
type Sliced struct {
	Written int64 `json:"Written"`
	Last    []Str `json:"Last"`
	Done    bool  `json:"Done"`
}

// SlicedOf renders a chunk's outcome for the wire.
func SlicedOf(s driver.Sliced) Sliced {
	return Sliced{Written: s.Written, Last: Strs(s.Last), Done: s.Done}
}

// Value rebuilds a chunk's outcome from the wire.
func (s Sliced) Value() driver.Sliced {
	return driver.Sliced{Written: s.Written, Last: Strings(s.Last), Done: s.Done}
}

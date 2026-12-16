package fold

import (
	"fmt"
	"slices"

	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

// setComment sets or removes the comment on a table, or on one of its columns.
func (f *folder) setComment(at int32, op ir.SetComment) {
	text := ""
	if op.Comment != nil {
		text = *op.Comment
	}

	f.rewrite(at, op.Kind(), op.Table, func(table schema.Table) (schema.Table, string) {
		if op.Column == "" {
			table.Comment = text

			return table, ""
		}

		at := slices.IndexFunc(table.Columns, func(c schema.Column) bool { return c.Name == op.Column })
		if at < 0 {
			return table, fmt.Sprintf("it holds no column %q", op.Column)
		}

		table.Columns = slices.Clone(table.Columns)
		table.Columns[at].Comment = text

		return table, ""
	})
}

package diff

import (
	"github.com/tosunlab/migr/internal/ir"
)

// A new table or column carries its comment inline, in create_table and add_column, and a dropped
// one records its comment in the from its drop carries -- so a comment is part of what a definition
// is, and a reversed drop puts it back with everything else. What is left for set_comment is a
// comment that changes on a table or column both schemas hold, and each one records the comment it
// replaces, so a generated migration's derived down puts it back exactly.

// planComments emits what the comments differ by on every table and column both schemas hold.
func (d *differ) planComments() {
	for _, table := range d.to.Tables {
		before, existed := d.from.Table(table.Name)
		if !existed {
			continue
		}

		d.comment(table.Name, "", before.Comment, table.Comment)

		for _, column := range table.Columns {
			if was, held := before.Column(column.Name); held {
				d.comment(table.Name, column.Name, was.Comment, column.Comment)
			}
		}
	}
}

// comment emits the set_comment that takes one comment from what it was to what it is to be, where they differ.
func (d *differ) comment(table, column, was, is string) {
	if was == is {
		return
	}

	d.emit(ir.SetComment{Table: table, Column: column, Comment: textOf(is),
		From: &ir.CommentDef{Comment: textOf(was)}})
}

// textOf renders a snapshot's comment as set_comment carries it: absent where there is none.
func textOf(comment string) *string {
	if comment == "" {
		return nil
	}

	return &comment
}

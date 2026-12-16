package diff

import (
	"github.com/tosunlab/migr/internal/ir"
)

// A comment is compared on every table and column the target schema holds, the new ones included:
// create_table and add_column carry no comment, so a commented object is created and then commented.
// Every set_comment records the comment it replaces -- none, for something new -- so a generated
// migration's derived down puts each one back exactly. A table or column whose creation was refused
// gets no comment either, since the operation would name something that is never going to be there.

// planComments emits what the two schemas' table and column comments differ by.
func (d *differ) planComments() {
	for _, table := range d.to.Tables {
		if d.absent[table.Name] {
			continue
		}

		before, _ := d.from.Table(table.Name)
		d.comment(table.Name, "", before.Comment, table.Comment)

		for _, column := range table.Columns {
			if d.missing[table.Name][column.Name] {
				continue
			}

			was, _ := before.Column(column.Name)
			d.comment(table.Name, column.Name, was.Comment, column.Comment)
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

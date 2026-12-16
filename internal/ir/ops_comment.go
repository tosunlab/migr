package ir

import "errors"

// errEmptyComment marks a comment of no text, which every engine reads as no comment at all.
var errEmptyComment = errors.New(`"comment" is empty; omit it to remove the comment`)

// SetComment sets, replaces or removes the comment on a table, or on one of its columns.
type SetComment struct {
	Table   string      `json:"table"`
	Column  string      `json:"column,omitempty"`
	Comment *string     `json:"comment,omitempty"`
	From    *CommentDef `json:"from,omitempty"`
}

// CommentDef is the comment a set_comment replaced, whose absent text means there was none.
type CommentDef struct {
	Comment *string `json:"comment,omitempty"`
}

// Kind returns the operation's discriminator.
func (o SetComment) Kind() Kind { return KindSetComment }

// Destructive reports whether the operation can lose data.
func (o SetComment) Destructive() bool { return false }

// Reverse restores the comment the operation replaced, which only a recorded prior one says.
func (o SetComment) Reverse() (Operation, error) {
	if o.From == nil {
		return nil, missingFrom(KindSetComment, "prior comment")
	}

	return SetComment{Table: o.Table, Column: o.Column, Comment: o.From.Comment,
		From: &CommentDef{Comment: o.Comment}}, nil
}

func (o SetComment) isOperation() {}

// MarshalJSON renders the operation with its discriminator first.
func (o SetComment) MarshalJSON() ([]byte, error) {
	type alias SetComment

	return marshalOp(KindSetComment, alias(o))
}

// Validate reports whether the operation names a table and carries no empty comment, new or prior.
func (o SetComment) Validate() error {
	if err := requireName("table", o.Table); err != nil {
		return err
	}

	if err := checkComment(o.Comment); err != nil {
		return err
	}

	if o.From != nil {
		return checkComment(o.From.Comment)
	}

	return nil
}

// checkComment refuses an empty comment, wherever one is carried.
func checkComment(comment *string) error {
	if comment != nil && *comment == "" {
		return errEmptyComment
	}

	return nil
}

// carriesComment reports whether an operation other than set_comment carries a comment, which irVersion 4 added.
func carriesComment(op Operation) bool {
	switch o := op.(type) {
	case CreateTable:
		return o.Comment != nil || commentedColumns(o.Columns)
	case AddColumn:
		return o.Column.Comment != nil
	case DropTable:
		return o.From != nil && (o.From.Comment != nil || commentedColumns(o.From.Columns))
	case DropColumn:
		return o.From != nil && o.From.Comment != nil
	default:
		return false
	}
}

// commentedColumns reports whether any of the columns carries a comment.
func commentedColumns(columns []Column) bool {
	for _, column := range columns {
		if column.Comment != nil {
			return true
		}
	}

	return false
}

package migr

import "errors"

// errEmptyComment marks a comment of no text, which every engine reads as no comment at all.
var errEmptyComment = errors.New(`"comment" is empty; omit it to remove the comment`)

// CommentDef is the comment a set_comment replaced, whose absent text means there was none.
type CommentDef struct {
	// Comment is the prior comment, nil where there was none.
	Comment *string `json:"comment,omitempty"`
}

// SetComment sets, replaces or removes the comment on a table, or on one of its columns.
type SetComment struct {
	// Table is the table the comment belongs to, or whose column does.
	Table string `json:"table"`
	// Column is the column the comment belongs to, omitted for the table's own comment.
	Column string `json:"column,omitempty"`
	// Comment is the new comment, nil to remove it and never empty.
	Comment *string `json:"comment,omitempty"`
	// From is the comment this replaced, as an empty object where there was none.
	From *CommentDef `json:"from,omitempty"`
}

// Kind names this operation, which is set_comment.
func (o SetComment) Kind() Kind { return KindSetComment }

// MarshalJSON renders the operation with its discriminator first.
func (o SetComment) MarshalJSON() ([]byte, error) {
	type alias SetComment

	return marshalOp(KindSetComment, alias(o))
}

// check reports a comment naming no table, or carrying an empty text, new or prior.
func (o SetComment) check() error {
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

// carriesComment reports whether an operation other than set_comment carries a comment, inline, as both value and pointer.
func carriesComment(op Operation) bool {
	switch o := op.(type) {
	case CreateTable:
		return o.Comment != nil || commentedColumns(o.Columns)
	case *CreateTable:
		return o != nil && (o.Comment != nil || commentedColumns(o.Columns))
	case AddColumn:
		return o.Column.Comment != nil
	case *AddColumn:
		return o != nil && o.Column.Comment != nil
	case DropTable:
		return o.From != nil && (o.From.Comment != nil || commentedColumns(o.From.Columns))
	case *DropTable:
		return o != nil && o.From != nil && (o.From.Comment != nil || commentedColumns(o.From.Columns))
	case DropColumn:
		return o.From != nil && o.From.Comment != nil
	case *DropColumn:
		return o != nil && o.From != nil && o.From.Comment != nil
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

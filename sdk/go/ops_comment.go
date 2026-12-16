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

	if o.Comment != nil && *o.Comment == "" {
		return errEmptyComment
	}

	if o.From != nil && o.From.Comment != nil && *o.From.Comment == "" {
		return errEmptyComment
	}

	return nil
}

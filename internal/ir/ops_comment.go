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

	if o.Comment != nil && *o.Comment == "" {
		return errEmptyComment
	}

	if o.From != nil && o.From.Comment != nil && *o.From.Comment == "" {
		return errEmptyComment
	}

	return nil
}

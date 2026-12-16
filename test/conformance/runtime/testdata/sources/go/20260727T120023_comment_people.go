package migrations

import (
	"context"

	migr "github.com/tosunlab/migr/sdk/go"
)

func init() { migr.Register(CommentPeople{}) }

// CommentPeople is the fixture for set_comment, which irVersion 4 added, over a table and a column.
type CommentPeople struct{}

// Up comments the table and one of its columns, recording what each comment replaced.
func (m CommentPeople) Up(ctx context.Context, s *migr.Schema) error {
	return s.Table("people").
		Comment("everyone who signed up").WasNone().
		CommentColumn("note", "a note about the account").Was("the note").
		Apply(ctx)
}

// Down restores each comment to what it was, in the order that undoes them.
func (m CommentPeople) Down(ctx context.Context, s *migr.Schema) error {
	return s.Table("people").
		CommentColumn("note", "the note").Was("a note about the account").
		Uncomment().Was("everyone who signed up").
		Apply(ctx)
}

package migrations

import (
	"context"

	migr "github.com/tosunlab/migr/sdk/go"
)

func init() { migr.Register(CommentedSignups{}) }

// CommentedSignups is the fixture for comments carried inline, which irVersion 4 added to the
// definitions themselves: a created table and an added column name their comments, and the drops
// that undo them record what they were.
type CommentedSignups struct{}

// Up creates a commented table and adds a commented column, each comment carried inline.
func (m CommentedSignups) Up(ctx context.Context, s *migr.Schema) error {
	if err := s.CreateTable("signups").
		Commented("everyone who signed up").
		Column("id", migr.UUID()).
		Column("email", migr.String(255)).Commented("where receipts go").
		PrimaryKey("id").
		Apply(ctx); err != nil {
		return err
	}

	return s.Table("signups").
		AddColumn("plan", migr.String(32)).Null().Commented("the tier").
		Apply(ctx)
}

// Down drops both, each recording the comment it carried so the reverse puts it back.
func (m CommentedSignups) Down(ctx context.Context, s *migr.Schema) error {
	if err := s.Table("signups").
		DropColumn("plan").Was(migr.Column{Name: "plan", Type: migr.String(32), Nullable: true,
		Comment: migr.Comment("the tier")}).
		Apply(ctx); err != nil {
		return err
	}

	return s.Table("signups").
		Drop().Was(migr.TableDef{
		Columns: []migr.Column{
			{Name: "id", Type: migr.UUID()},
			{Name: "email", Type: migr.String(255), Comment: migr.Comment("where receipts go")},
		},
		PrimaryKey: []string{"id"},
		Comment:    migr.Comment("everyone who signed up"),
	}).
		Apply(ctx)
}

package migrations

import (
	"context"

	migr "github.com/tosunlab/migr/sdk/go"
)

func init() { migr.Register(IndexSignups{}) }

// IndexSignups is the fixture for the index fields irVersion 4 added: a partial unique index, an
// expression index, and the drops that record each so the reverse rebuilds it.
type IndexSignups struct{}

// Up adds a partial unique index and an index with an expression in its key.
func (m IndexSignups) Up(ctx context.Context, s *migr.Schema) error {
	if err := s.Table("people").
		AddIndex("uq_people_live_email", "email").Where("deleted_at IS NULL").Unique().
		Apply(ctx); err != nil {
		return err
	}

	return s.Table("people").
		AddIndexOn("idx_people_lower_email", migr.Key("id"), migr.Expr("lower(email)")).
		Apply(ctx)
}

// Down drops both, each recording its whole definition so the reverse rebuilds the same index.
func (m IndexSignups) Down(ctx context.Context, s *migr.Schema) error {
	if err := s.Table("people").
		DropIndex("idx_people_lower_email").
		Was(migr.IndexDef{Keys: []migr.IndexKey{migr.Key("id"), migr.Expr("lower(email)")}}).
		Apply(ctx); err != nil {
		return err
	}

	return s.Table("people").
		DropIndex("uq_people_live_email").
		Was(migr.IndexDef{Columns: []string{"email"}, Where: "deleted_at IS NULL", Unique: true}).
		Apply(ctx)
}

package migrations

import (
	"context"

	migr "github.com/tosunlab/migr/sdk/go"
)

func init() { migr.Register(IdentityTickets{}) }

// IdentityTickets is the fixture for identity columns, which irVersion 4 added to a Column: a created
// table with a by_default key, one with an always key, an added identity column, and the drops that
// record each.
type IdentityTickets struct{}

// Up creates a by_default-numbered table, an always-numbered one, and adds a by_default column.
func (m IdentityTickets) Up(ctx context.Context, s *migr.Schema) error {
	if err := s.CreateTable("tickets").
		Column("id", migr.Int64()).Identity().
		Column("title", migr.String(255)).
		PrimaryKey("id").
		Apply(ctx); err != nil {
		return err
	}

	if err := s.CreateTable("events").
		Column("id", migr.Int64()).IdentityAlways().
		Column("label", migr.String(255)).
		PrimaryKey("id").
		Apply(ctx); err != nil {
		return err
	}

	return s.Table("tickets").
		AddColumn("reference", migr.Int64()).Identity().
		Apply(ctx)
}

// Down drops each, recording how it was numbered so the reverse rebuilds the same column.
func (m IdentityTickets) Down(ctx context.Context, s *migr.Schema) error {
	if err := s.Table("tickets").
		DropColumn("reference").Was(migr.Column{Name: "reference", Type: migr.Int64(),
		Identity: migr.IdentityByDefault}).
		Apply(ctx); err != nil {
		return err
	}

	if err := s.Table("events").
		Drop().Was(migr.TableDef{Columns: []migr.Column{
		{Name: "id", Type: migr.Int64(), Identity: migr.IdentityAlways},
		{Name: "label", Type: migr.String(255)},
	}, PrimaryKey: []string{"id"}}).
			Apply(ctx); err != nil {
		return err
	}

	return s.Table("tickets").
		Drop().Was(migr.TableDef{Columns: []migr.Column{
		{Name: "id", Type: migr.Int64(), Identity: migr.IdentityByDefault},
		{Name: "title", Type: migr.String(255)},
	}, PrimaryKey: []string{"id"}}).
			Apply(ctx)
}

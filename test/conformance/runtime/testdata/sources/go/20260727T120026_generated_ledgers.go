package migrations

import (
	"context"

	migr "github.com/tosunlab/migr/sdk/go"
)

func init() { migr.Register(GeneratedLedgers{}) }

// GeneratedLedgers is the fixture for generated columns, which irVersion 4 added to a Column: a
// created table with a stored one, an added virtual one, and the drops that record each.
type GeneratedLedgers struct{}

// Up creates a table whose tax is stored-generated and adds a virtual-generated column.
func (m GeneratedLedgers) Up(ctx context.Context, s *migr.Schema) error {
	if err := s.CreateTable("ledgers").
		Column("id", migr.UUID()).
		Column("price", migr.Int64()).
		Column("tax", migr.Int64()).GeneratedStored("price / 5").
		PrimaryKey("id").
		Apply(ctx); err != nil {
		return err
	}

	return s.Table("ledgers").
		AddColumn("double_price", migr.Int64()).Null().GeneratedVirtual("price * 2").
		Apply(ctx)
}

// Down drops both, each recording how it was generated so the reverse rebuilds the same column.
func (m GeneratedLedgers) Down(ctx context.Context, s *migr.Schema) error {
	if err := s.Table("ledgers").
		DropColumn("double_price").Was(migr.Column{Name: "double_price", Type: migr.Int64(),
		Nullable: true, Generated: &migr.Generated{Expression: "price * 2",
			Storage: migr.StorageVirtual}}).
		Apply(ctx); err != nil {
		return err
	}

	return s.Table("ledgers").
		Drop().Was(migr.TableDef{Columns: []migr.Column{
		{Name: "id", Type: migr.UUID()},
		{Name: "price", Type: migr.Int64()},
		{Name: "tax", Type: migr.Int64(), Generated: &migr.Generated{Expression: "price / 5",
			Storage: migr.StorageStored}},
	}, PrimaryKey: []string{"id"}}).
			Apply(ctx)
}

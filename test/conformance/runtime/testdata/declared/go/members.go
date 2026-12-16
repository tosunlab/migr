package schema

import (
	"context"

	migr "github.com/tosunlab/migr/sdk/go"
)

func init() {
	migr.DeclareSchema(func(ctx context.Context, s *migr.Schema) error {
		if err := s.CreateTable("members").
			Column("id", migr.UUID()).
			Column("account_id", migr.UUID()).
			PrimaryKey("id").
			Apply(ctx); err != nil {
			return err
		}

		if err := s.Table("members").
			AddForeignKey("fk_members_account", []string{"account_id"}, "accounts", []string{"id"}).
			Apply(ctx); err != nil {
			return err
		}

		return s.View("active_members").Create("SELECT id, email FROM accounts").Apply(ctx)
	})
}

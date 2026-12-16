// Package schema is the declared-schema conformance fixture expressed in Go.
package schema

import (
	"context"

	migr "github.com/tosunlab/migr/sdk/go"
)

func init() {
	migr.DeclareSchema(func(ctx context.Context, s *migr.Schema) error {
		if err := s.CreateTable("accounts").
			Column("id", migr.UUID()).
			Column("email", migr.String(255)).
			PrimaryKey("id").
			Apply(ctx); err != nil {
			return err
		}

		return s.Table("accounts").AddIndex("idx_accounts_email", "email").Apply(ctx)
	})
}

package migrations

import (
	"context"

	migr "github.com/tosunlab/migr/sdk/go"
)

func init() { migr.Register(SquashEarly{}) }

// SquashEarly is the fixture for the squash declaration, which every SDK reports identically.
type SquashEarly struct{}

// Replaces declares the earlier migrations this squash folded in.
func (m SquashEarly) Replaces() []string {
	return []string{"20260101T090000", "20260102T090000"}
}

// Up indexes one column.
func (m SquashEarly) Up(ctx context.Context, s *migr.Schema) error {
	return s.Table("people").AddIndex("idx_people_name", "name").Apply(ctx)
}

// Down removes it, recording which column it covered.
func (m SquashEarly) Down(ctx context.Context, s *migr.Schema) error {
	return s.Table("people").DropIndex("idx_people_name").Was(migr.Columns("name")).Apply(ctx)
}

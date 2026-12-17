package migrations

import (
	"context"

	migr "github.com/tosunlab/migr/sdk/go"
)

func init() { migr.Register(CountInvoices{}) }

// CountInvoices is the fixture for the sequence operations irVersion 4 added: create, alter and drop.
type CountInvoices struct{}

// created is how the sequence counts when it is first stand up, stated down to its last attribute.
func (m CountInvoices) created() migr.SequenceDef {
	return migr.SequenceDef{Start: migr.Count(1000), Increment: migr.Count(-5),
		Min: migr.Count(-100), Max: migr.Count(1000000), Cache: migr.Count(20), Cycle: true}
}

// restated is how the sequence counts after the alter, which reserves more and steps further.
func (m CountInvoices) restated() migr.SequenceDef {
	return migr.SequenceDef{Start: migr.Count(1000), Increment: migr.Count(-10),
		Min: migr.Count(-100), Max: migr.Count(1000000), Cache: migr.Count(50), Cycle: true}
}

// Up creates the sequence and then restates how it counts, recording the definition it replaced.
func (m CountInvoices) Up(ctx context.Context, s *migr.Schema) error {
	return s.Sequence("invoice_numbers").
		Create(m.created()).
		Alter(m.restated()).Was(m.created()).
		Apply(ctx)
}

// Down puts the count back the way it was and then removes the sequence, recording how it counted.
func (m CountInvoices) Down(ctx context.Context, s *migr.Schema) error {
	return s.Sequence("invoice_numbers").
		Alter(m.created()).Was(m.restated()).
		Drop().Was(m.created()).
		Apply(ctx)
}

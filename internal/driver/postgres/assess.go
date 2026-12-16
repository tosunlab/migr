package postgres

import (
	"context"

	"github.com/tosunlab/migr/internal/capability"
	"github.com/tosunlab/migr/internal/ir"
)

// Assess lowers an append-only enum change to its cheaper cost where migr owns the type and this column alone uses it.
func (c *pgConn) Assess(ctx context.Context, op ir.Operation, v capability.Verdict,
) (capability.Verdict, error) {
	if v.Condition() == "" {
		return v, nil
	}

	altered, ok := op.(ir.AlterColumn)
	if !ok {
		return v, nil
	}

	lowers, err := c.ownedSingleUser(ctx, altered)
	if err != nil || !lowers {
		return v, err
	}

	return v.Confirmed(), nil
}

// ownedSingleUser reports whether a column's live enum type is migr's own and used by no other column.
func (c *pgConn) ownedSingleUser(ctx context.Context, op ir.AlterColumn) (bool, error) {
	live, err := c.liveColumnOf(ctx, op.Table, op.Column)
	if err != nil || !live.enum || !live.owned {
		return false, err
	}

	others, err := c.otherUsers(ctx, live.typeName, op.Table, op.Column)

	return others == 0, err
}

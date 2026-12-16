package postgres

import (
	"context"
	"fmt"

	"github.com/tosunlab/migr/internal/driver"
)

// sizeQuery reads a table's whole footprint, TOAST and indexes included, NULL where the search path finds no such table.
const sizeQuery = `SELECT pg_total_relation_size(to_regclass($1))`

// TableSize reads how many bytes a table holds, resolving its name the way an unqualified statement does.
func (c *pgConn) TableSize(ctx context.Context, table string) (int64, bool, error) {
	var size *int64

	if err := c.runner().QueryRow(ctx, sizeQuery, quote(table)).Scan(&size); err != nil {
		return 0, false, fmt.Errorf("reading the size of %s: %w", table, err)
	}

	if size == nil {
		return 0, false, nil
	}

	return *size, true, nil
}

// compile-time proof that this session reports a table's size.
var _ driver.Sizer = (*pgConn)(nil)

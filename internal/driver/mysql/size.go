package mysql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/tosunlab/migr/internal/driver"
)

// existsQuery finds a table in the connected schema, no row where there is no such table.
const existsQuery = `SELECT 1 FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ?`

// The tablespace file of a file-per-table table, on each variant: the disk a drop gives back. information_schema.TABLES
// is not read for this, because DATA_LENGTH is InnoDB's persisted statistics, recalculated in the background: measured on
// MySQL 8.0 and MariaDB 11.4, a table just filled with 1.8 MB of rows read as 16 KB there and 10 MB here.
const (
	mysqlTablespaceQuery   = `SELECT ALLOCATED_SIZE FROM information_schema.INNODB_TABLESPACES WHERE NAME = ?`
	mariadbTablespaceQuery = `SELECT ALLOCATED_SIZE FROM information_schema.INNODB_SYS_TABLESPACES WHERE NAME = ?`
)

// ErrSizeHidden marks a table size this user may not read, since InnoDB's tablespaces are behind PROCESS.
var ErrSizeHidden = errors.New("InnoDB shows a table's tablespace only to a user holding PROCESS -- grant it so migr " +
	"can say how much a drop gives back")

// ErrNoTablespace marks a table with no tablespace of its own, whose size this driver will not estimate.
var ErrNoTablespace = errors.New("the table has no tablespace of its own (innodb_file_per_table was off when it " +
	"was created), and InnoDB's statistics are too stale to stand in for one")

// TableSize reads how many bytes a table's own tablespace file holds, which is what dropping it gives back.
func (c *mysqlConn) TableSize(ctx context.Context, table string) (int64, bool, error) {
	var exists int

	err := c.runner().QueryRowContext(ctx, existsQuery, table).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}

	if err != nil {
		return 0, false, fmt.Errorf("finding %s: %w", table, err)
	}

	var size int64

	err = c.runner().QueryRowContext(ctx, c.tablespaceQuery(), c.database+"/"+storedName(table, c.folding)).Scan(&size)

	switch {
	case hasNumber(err, privilegeRefused):
		return 0, true, ErrSizeHidden
	case errors.Is(err, sql.ErrNoRows):
		return 0, true, ErrNoTablespace
	case err != nil:
		return 0, true, fmt.Errorf("reading the size of %s: %w", table, err)
	default:
		return size, true, nil
	}
}

// tablespaceQuery is where this variant lists its tablespaces.
func (c *mysqlConn) tablespaceQuery() string {
	if c.version.variant == MariaDB {
		return mariadbTablespaceQuery
	}

	return mysqlTablespaceQuery
}

// compile-time proof that this session reports a table's size.
var _ driver.Sizer = (*mysqlConn)(nil)

package driver

import "context"

// Sizer is a session that can say how much storage one of its tables holds, which a report weighs a drop by.
type Sizer interface {
	// TableSize returns a table's bytes and true, false where no such table exists, and true with an error saying why where its size cannot be read.
	TableSize(ctx context.Context, table string) (int64, bool, error)
}

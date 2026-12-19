package consumer

import (
	"example.test/internal/driver"
	"example.test/internal/history"
)

// use exercises every assertion shape the driver.As rule judges.
func use(conn any, store any) {
	_, _ = conn.(driver.Shadower)
	_, _ = conn.(driver.Expander)
	_, _ = store.(history.Checkpointer)
	_, _ = conn.(driver.LockBusyError)
	_, _ = conn.(*driver.LockBusyError)

	switch conn.(type) {
	case driver.Shadower:
		_ = conn
	}
}

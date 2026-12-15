package sqlite

import (
	"os"
	"testing"
	"time"
)

// asProcess makes this test binary a bare process a lock record can name: exit to leave a dead pid, sleep to hold a live one.
const asProcess = "MIGR_SQLITE_TEST_AS_PROCESS"

// TestMain runs the binary as such a process where a test asked for one, and as the test suite otherwise.
func TestMain(m *testing.M) {
	switch os.Getenv(asProcess) {
	case "exit":
		os.Exit(0)
	case "sleep":
		time.Sleep(time.Minute)
		os.Exit(0)
	}

	os.Exit(m.Run())
}

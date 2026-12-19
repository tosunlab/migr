package consumer

import "example.test/internal/driver"

// useInTest asserts to a driver interface but is exempt because it lives in a test file.
func useInTest(conn any) {
	_, _ = conn.(driver.Shadower)
}

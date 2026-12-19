package driver

// Shadower is an optional interface a session may implement.
type Shadower interface {
	Cutover() error
}

// Expander is another optional interface a session may implement.
type Expander interface {
	Expand() error
}

// LockBusyError is a concrete error type, not an interface.
type LockBusyError struct {
	Table string
}

// internalUse asserts to its own interfaces and is exempt because it lives in internal/driver.
func internalUse(conn any) {
	_, _ = conn.(Shadower)
	_, _ = conn.(Expander)
}

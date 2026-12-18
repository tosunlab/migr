package history

// Checkpointer is an optional history-store interface.
type Checkpointer interface {
	Checkpoints() error
}

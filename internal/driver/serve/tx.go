package serve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/tosunlab/migr/internal/driver/wire"
)

// begin opens a transaction by running the real Transact on a goroutine whose work parks until End.
func (s *server) begin(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.LockParams](params)
	if err != nil {
		return nil, err
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	entry, err := s.conn(p.Conn)
	if err != nil {
		return nil, err
	}

	tx := &txEntry{conn: entry, finish: make(chan bool, 1), done: make(chan error, 1)}
	started := make(chan struct{})

	go s.runTransaction(entry, tx, started)

	select {
	case <-started:
		return wire.BeginResult{Tx: s.registerTx(tx)}, nil
	case err := <-tx.done:
		return nil, err
	}
}

// runTransaction runs the real Transact, parking its work until End sends a commit-or-rollback decision.
func (s *server) runTransaction(entry *connEntry, tx *txEntry, started chan struct{}) {
	tx.done <- entry.conn.Transact(entry.ctx, func(context.Context) error {
		close(started)

		select {
		case commit := <-tx.finish:
			if commit {
				return nil
			}

			return errRollback
		case <-entry.ctx.Done():
			return errRollback
		}
	})
}

// registerTx stores an open transaction under a handle.
func (s *server) registerTx(tx *txEntry) string {
	s.mu.Lock()
	defer s.mu.Unlock()

	handle := s.handleFor("t")
	s.txs[handle] = tx

	return handle
}

// end commits or rolls back a transaction and returns whatever the real Transact returned.
func (s *server) end(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[wire.EndParams](params)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	tx := s.txs[p.Tx]
	delete(s.txs, p.Tx)
	s.mu.Unlock()

	if tx == nil {
		return nil, fmt.Errorf("unknown transaction handle %q", p.Tx)
	}

	tx.finish <- p.Commit
	outcome := <-tx.done

	if p.Commit {
		return struct{}{}, outcome
	}

	return struct{}{}, withoutRollback(outcome)
}

// withoutRollback removes the synthetic rollback sentinel, leaving only a real rollback failure.
func withoutRollback(err error) error {
	if err == nil || !errors.Is(err, errRollback) {
		return err
	}

	joined, ok := err.(interface{ Unwrap() []error })
	if !ok {
		return nil
	}

	var rest []error

	for _, e := range joined.Unwrap() {
		if !errors.Is(e, errRollback) {
			rest = append(rest, e)
		}
	}

	return errors.Join(rest...)
}

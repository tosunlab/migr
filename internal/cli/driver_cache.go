package cli

import (
	"context"
	"errors"
	"log/slog"
	"sync"

	"github.com/tosunlab/migr/internal/driver"
)

// lifecycleDriver is a driver, such as a plugin proxy, bound to a command's context, logger and lifetime.
type lifecycleDriver interface {
	// Bind ties the driver's calls made without a caller's context to ctx, so an interrupt reaches them.
	Bind(ctx context.Context)
	// SetLogger routes the driver's own log lines through the command's logger.
	SetLogger(log *slog.Logger)
	// Close ends the driver and whatever it holds.
	Close(ctx context.Context) error
}

// builtDrivers caches one constructed driver per database for a command's life, closing each at the end.
type builtDrivers struct {
	// bind is the command's context, which a constructed driver's background calls are tied to.
	bind context.Context
	// mu guards the cache against the parallel databases a group fan-out runs.
	mu sync.Mutex
	// byKey holds one driver per database key, built once and shared.
	byKey map[string]driver.Driver
}

// newBuiltDrivers returns an empty cache whose drivers' background calls end when ctx is canceled.
func newBuiltDrivers(ctx context.Context) *builtDrivers {
	return &builtDrivers{bind: ctx, byKey: make(map[string]driver.Driver)}
}

// get returns the driver cached under key, building and binding it on first use.
func (b *builtDrivers) get(key string, log *slog.Logger, build func() (driver.Driver, error)) (driver.Driver, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if d, ok := b.byKey[key]; ok {
		return d, nil
	}

	d, err := build()
	if err != nil {
		return nil, err
	}

	if lc, ok := d.(lifecycleDriver); ok {
		lc.Bind(b.bind)
		lc.SetLogger(log)
	}

	b.byKey[key] = d

	return d, nil
}

// close ends every cached driver, so no plugin process outlives the command that started it.
func (b *builtDrivers) close(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	var err error

	for _, d := range b.byKey {
		if lc, ok := d.(lifecycleDriver); ok {
			err = errors.Join(err, lc.Close(ctx))
		}
	}

	b.byKey = nil

	return err
}

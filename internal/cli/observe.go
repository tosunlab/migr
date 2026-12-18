package cli

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/tosunlab/migr/internal/config"
	"github.com/tosunlab/migr/internal/engine"
	"github.com/tosunlab/migr/internal/history"
	"github.com/tosunlab/migr/internal/metrics"
	"github.com/tosunlab/migr/internal/notify"
	"github.com/tosunlab/migr/internal/remedy"
)

// flushWait is how long migr waits, as it exits, for notifications still queued to be posted.
const flushWait = 10 * time.Second

// changing are the commands that change a database, whose failure an operator not watching needs to hear about.
var changing = []string{"migr up", "migr down", "migr cutover", "migr seed", "migr seed down"}

// running are the commands that run migrations or seeds, which can run long and so are the ones serving metrics.
//
// Any other command leaves the address alone, so a migr status or migr cutover started beside a long
// run never takes the port that run is serving on.
var running = []string{"migr up", "migr down", "migr seed", "migr seed down"}

// observers is what one migr process tells operators through, shared by every database a fan-out runs.
type observers struct {
	// mu guards everything below.
	mu sync.Mutex
	// started reports that migr.yaml was read for webhooks and a metrics address, which happens once.
	started bool
	// notifier posts events, nil where migr.yaml names no webhook.
	notifier *notify.Notifier
	// registry holds the metrics, nil where migr.yaml serves none.
	registry *metrics.Registry
	// server serves the registry, nil where it serves none or could not listen.
	server *metrics.Server
	// told remembers each hold and cutover already posted, so a run reporting one many times posts it once.
	told map[string]bool
}

// start reads migr.yaml's webhooks, and its metrics address for a command that runs migrations, once per process.
func (o *observers) start(cfg *config.Config, log *slog.Logger, serves bool) {
	o.mu.Lock()
	defer o.mu.Unlock()

	if o.started {
		return
	}

	o.started = true
	o.told = make(map[string]bool)

	if len(cfg.Notifications.Webhooks) > 0 {
		o.notifier = notify.New(cfg.Notifications.Webhooks, log)
	}

	if cfg.Metrics.Listen == "" || !serves {
		return
	}

	o.registry = metrics.NewRegistry()

	server, err := metrics.Serve(context.Background(), cfg.Metrics.Listen, o.registry, log)
	if err != nil {
		log.Warn("metrics are not served, and the run goes on: "+err.Error(), "listen", cfg.Metrics.Listen)

		return
	}

	o.server = server
	log.Info("serving metrics", "address", "http://"+server.Addr()+"/metrics")
}

// close posts what is still queued and stops serving metrics, as migr exits.
func (o *observers) close(log *slog.Logger) {
	o.mu.Lock()
	notifier, server := o.notifier, o.server
	o.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), flushWait)
	defer cancel()

	notifier.Close(ctx)

	if server == nil {
		return
	}

	if err := server.Shutdown(ctx); err != nil && log != nil {
		log.Warn("the metrics endpoint did not stop cleanly", "error", err)
	}
}

// send posts an event where migr.yaml names a webhook.
func (o *observers) send(e notify.Event) {
	o.mu.Lock()
	notifier := o.notifier
	o.mu.Unlock()

	notifier.Send(e)
}

// once reports whether a moment is being told for the first time, remembering it.
func (o *observers) once(key string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()

	if o.told[key] {
		return false
	}

	o.told[key] = true

	return true
}

// metrics returns the registry, nil where nothing is served.
func (o *observers) metrics() *metrics.Registry {
	o.mu.Lock()
	defer o.mu.Unlock()

	return o.registry
}

// attach has a run report to the webhooks and the metrics beside what it already logs.
func (o *observers) attach(options engine.Options, database string, unattended bool,
	clock func() time.Time) engine.Options {
	options.Shadowed = both(options.Shadowed, o.shadowed(database, unattended, clock))
	options.Progress = both(options.Progress, o.progressed(database))
	options.Retried = both(options.Retried, o.retried(database))

	return options
}

// both calls one callback and then another, either of which may be unset.
func both[T any](first, second func(T)) func(T) {
	return func(v T) {
		if first != nil {
			first(v)
		}

		if second != nil {
			second(v)
		}
	}
}

// shadowed reports a shadow-table migration's moments: its lag and counts as metrics, its hold and cutover as events.
func (o *observers) shadowed(database string, unattended bool, clock func() time.Time) func(engine.ShadowProgress) {
	return func(p engine.ShadowProgress) {
		labels := []string{database, p.Migration.Filename(), p.Table}

		if registry := o.metrics(); registry != nil {
			registry.Set(metrics.ShadowHolding, boolean(p.Holding && p.Stage != history.StageCutOver), labels...)
			registry.Set(metrics.ShadowLag, p.Behind.Seconds(), labels...)
			registry.Set(metrics.ShadowCopied, float64(p.Copied), labels...)
			registry.Set(metrics.ShadowApplied, float64(p.Applied), labels...)
		}

		event := notify.Event{Database: database, Command: "up", Migration: p.Migration.Filename(),
			Version: p.Migration.Version, Table: p.Table, At: clock()}

		switch {
		case p.Stage == history.StageCutOver && o.once(database+"\x00cutover\x00"+p.Migration.Version):
			event.Kind = config.EventCutover
		case p.Holding && !unattended && o.once(database+"\x00hold\x00"+p.Migration.Version):
			behind := p.Behind.Milliseconds()
			event.Kind, event.Behind = config.EventHold, &behind
		default:
			return
		}

		o.send(event)
	}
}

// progressed counts a data migration's chunks and rows as they commit.
func (o *observers) progressed(database string) func(engine.Progress) {
	var (
		mu   sync.Mutex
		seen = map[string][2]int64{}
	)

	return func(p engine.Progress) {
		registry := o.metrics()
		if registry == nil || p.Waiting {
			return
		}

		key := fmt.Sprintf("%s\x00%d", p.Migration.Version, p.Index)

		mu.Lock()
		last := seen[key]
		seen[key] = [2]int64{p.Chunks, p.Written}
		mu.Unlock()

		labels := []string{database, p.Migration.Filename(), p.Table}
		registry.Add(metrics.ChunksCommitted, float64(p.Chunks-last[0]), labels...)
		registry.Add(metrics.ChunkRows, float64(p.Written-last[1]), labels...)
	}
}

// retried counts each statement retried after giving up on a lock, and the time spent backing off first.
func (o *observers) retried(database string) func(engine.Retry) {
	return func(r engine.Retry) {
		registry := o.metrics()
		if registry == nil {
			return
		}

		migration := r.Migration.Filename()
		if r.History {
			migration = "history"
		}

		registry.Add(metrics.LockRetries, 1, database, migration)
		registry.Add(metrics.LockBackoff, r.Wait.Seconds(), database, migration)
	}
}

// boolean renders a condition as the 1 or 0 a gauge holds.
func boolean(held bool) float64 {
	if held {
		return 1
	}

	return 0
}

// reportFailures wraps every command that changes a database, so its failure is posted where a webhook wants it.
func reportFailures(root *cobra.Command, opts *options) {
	var walk func(cmd *cobra.Command)

	walk = func(cmd *cobra.Command) {
		if cmd.RunE != nil && slices.Contains(changing, cmd.CommandPath()) {
			run := cmd.RunE
			cmd.RunE = func(cmd *cobra.Command, args []string) error {
				opts.serving = slices.Contains(running, cmd.CommandPath())
				err := run(cmd, args)
				if err != nil && ExitCode(err) != ExitAwaiting && opts.resolved != "" {
					opts.observe.send(notify.Event{Kind: config.EventFailure, Database: opts.resolved,
						Command: strings.TrimPrefix(cmd.CommandPath(), "migr "), Code: ExitCode(err),
						Error: err.Error(), Next: remedy.Of(err), At: opts.clock()})
				}

				return err
			}
		}

		for _, sub := range cmd.Commands() {
			walk(sub)
		}
	}

	walk(root)
}

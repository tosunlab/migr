// Package metrics serves what a migr run is doing in Prometheus's text format, written by hand so it adds no dependency.
package metrics

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Kind is a metric's Prometheus type.
type Kind string

// The two types migr exposes.
const (
	// Gauge is a value that goes up and down.
	Gauge Kind = "gauge"
	// Counter is a value that only goes up.
	Counter Kind = "counter"
)

// Family is one metric: its name, what it means, its type, and the labels each sample carries.
type Family struct {
	// Name is the metric's name, as Prometheus stores it.
	Name string
	// Help says what it measures, in one line.
	Help string
	// Kind is its type.
	Kind Kind
	// Labels name what tells its samples apart, in the order every sample gives them.
	Labels []string
}

// The metrics a run exposes, each labeled with the database it is about.
var (
	// ShadowHolding is 1 while a shadow-table migration waits for its cutover to be confirmed.
	ShadowHolding = Family{Name: "migr_shadow_holding", Kind: Gauge, Labels: shadowLabels,
		Help: "1 while a shadow-table migration holds its copy in sync waiting for its cutover, else 0."}
	// ShadowLag is how far a shadow copy's change stream trailed the log at its last read.
	ShadowLag = Family{Name: "migr_shadow_lag_seconds", Kind: Gauge, Labels: shadowLabels,
		Help: "How far a shadow copy's change stream trailed the log at its last read, in seconds."}
	// ShadowCopied is how many rows a shadow copy has written.
	ShadowCopied = Family{Name: "migr_shadow_rows_copied", Kind: Gauge, Labels: shadowLabels,
		Help: "Rows copied into a shadow table so far."}
	// ShadowApplied is how many captured changes a shadow copy has applied.
	ShadowApplied = Family{Name: "migr_shadow_changes_applied", Kind: Gauge, Labels: shadowLabels,
		Help: "Captured changes applied to a shadow table so far."}
	// ChunksCommitted counts the chunks a data migration committed.
	ChunksCommitted = Family{Name: "migr_chunks_committed_total", Kind: Counter, Labels: shadowLabels,
		Help: "Chunks a data migration committed, each in a transaction of its own."}
	// ChunkRows counts the rows those chunks wrote.
	ChunkRows = Family{Name: "migr_chunk_rows_written_total", Kind: Counter, Labels: shadowLabels,
		Help: "Rows those chunks changed or inserted."}
	// LockRetries counts the statements retried after giving up on a lock.
	LockRetries = Family{Name: "migr_lock_retries_total", Kind: Counter, Labels: retryLabels,
		Help: "Statements retried after giving up waiting for a lock."}
	// LockBackoff counts the time spent backing off before those retries.
	LockBackoff = Family{Name: "migr_lock_backoff_seconds_total", Kind: Counter, Labels: retryLabels,
		Help: "Seconds spent backing off before retrying a statement that gave up on a lock."}
)

// shadowLabels tell a table's samples apart: the database, the migration, and the table.
var shadowLabels = []string{"database", "migration", "table"}

// retryLabels tell a retry's samples apart: the database and the migration.
var retryLabels = []string{"database", "migration"}

// families is every metric, in the order they are rendered.
var families = []Family{ShadowHolding, ShadowLag, ShadowCopied, ShadowApplied, ChunksCommitted, ChunkRows,
	LockRetries, LockBackoff}

// Registry holds every sample a run has reported, safe for the runs a fan-out starts at once.
type Registry struct {
	// mu guards samples.
	mu sync.Mutex
	// samples are the values, by metric name and then by rendered label set.
	samples map[string]map[string]float64
}

// NewRegistry returns a registry holding no sample.
func NewRegistry() *Registry {
	return &Registry{samples: make(map[string]map[string]float64)}
}

// Set records a gauge's value for one label set.
func (r *Registry) Set(f Family, value float64, labels ...string) {
	r.update(f, labels, func(float64) float64 { return value })
}

// Add adds to a counter for one label set, ignoring a negative amount a counter cannot take.
func (r *Registry) Add(f Family, delta float64, labels ...string) {
	if delta < 0 {
		return
	}

	r.update(f, labels, func(old float64) float64 { return old + delta })
}

// update changes one sample under the lock.
func (r *Registry) update(f Family, labels []string, change func(float64) float64) {
	key := labelSet(f.Labels, labels)

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.samples[f.Name] == nil {
		r.samples[f.Name] = make(map[string]float64)
	}

	r.samples[f.Name][key] = change(r.samples[f.Name][key])
}

// labelSet renders label names and values as Prometheus writes them inside braces.
func labelSet(names, values []string) string {
	pairs := make([]string, 0, len(names))
	for i, name := range names {
		value := ""
		if i < len(values) {
			value = values[i]
		}

		pairs = append(pairs, name+`="`+escape(value)+`"`)
	}

	return strings.Join(pairs, ",")
}

// escape writes a label value the way the text format requires: backslash, quote and newline escaped.
func escape(value string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(value)
}

// Render writes every metric that has a sample in Prometheus's text format, samples sorted so a scrape reads stably.
func (r *Registry) Render() string {
	r.mu.Lock()
	defer r.mu.Unlock()

	var b strings.Builder

	for _, f := range families {
		samples := r.samples[f.Name]
		if len(samples) == 0 {
			continue
		}

		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s %s\n", f.Name, f.Help, f.Name, f.Kind)

		keys := make([]string, 0, len(samples))
		for key := range samples {
			keys = append(keys, key)
		}

		slices.Sort(keys)

		for _, key := range keys {
			fmt.Fprintf(&b, "%s{%s} %s\n", f.Name, key, strconv.FormatFloat(samples[key], 'g', -1, 64))
		}
	}

	return b.String()
}

// Handler serves the registry at whatever path it is mounted on.
func (r *Registry) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		_, _ = w.Write([]byte(r.Render()))
	})
}

// Server serves one registry at /metrics while a command runs.
type Server struct {
	// http is the listening server.
	http *http.Server
	// addr is where it listens, which a port of 0 leaves the system to choose.
	addr string
}

// Serve starts serving a registry at /metrics on an address, returning once it listens.
func Serve(ctx context.Context, addr string, registry *Registry, log *slog.Logger) (*Server, error) {
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("listening on %s for metrics: %w", addr, err)
	}

	mux := http.NewServeMux()
	mux.Handle("/metrics", registry.Handler())

	s := &Server{http: &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}, addr: listener.Addr().String()}

	go func() {
		if err := s.http.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Warn("the metrics endpoint stopped serving", "address", s.addr, "error", err)
		}
	}()

	return s, nil
}

// Addr is where the server listens.
func (s *Server) Addr() string {
	return s.addr
}

// Shutdown stops serving, waiting at most until ctx ends for a scrape in flight.
func (s *Server) Shutdown(ctx context.Context) error {
	if err := s.http.Shutdown(ctx); err != nil {
		return fmt.Errorf("stopping the metrics endpoint: %w", err)
	}

	return nil
}

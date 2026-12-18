// Package notify posts the moments an operator not watching a terminal needs to hear about to webhooks.
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/tosunlab/migr/internal/config"
)

// timeout bounds one delivery, so a receiver that never answers holds up nothing but itself.
const timeout = 5 * time.Second

// pending is how many events wait for delivery before a new one is dropped rather than block the run.
const pending = 64

// Event is one moment worth telling an operator about, as the fields a webhook receives.
type Event struct {
	// Kind is which moment it is.
	Kind config.Event `json:"event"`
	// Database is the database it happened on, as migr.yaml names it.
	Database string `json:"database"`
	// Command is the migr command that was running, such as "up".
	Command string `json:"command,omitempty"`
	// Migration is the migration it happened in, absent for a failure that names none.
	Migration string `json:"migration,omitempty"`
	// Version is that migration's version, which migr cutover --confirm takes.
	Version string `json:"version,omitempty"`
	// Table is the table a shadow-table migration changes, absent outside one.
	Table string `json:"table,omitempty"`
	// Behind is how far a held copy's change stream trailed, in milliseconds, absent outside a hold.
	Behind *int64 `json:"behind_ms,omitempty"`
	// Code is the exit code a failure ended with, absent for anything else.
	Code int `json:"code,omitempty"`
	// Error states what failed, absent for anything else.
	Error string `json:"error,omitempty"`
	// Next is what to do about it, as the failure itself says.
	Next string `json:"next,omitempty"`
	// At is when it happened.
	At time.Time `json:"at"`
}

// Text renders the event as the one message a chat channel shows.
func (e Event) Text() string {
	switch e.Kind {
	case config.EventHold:
		return fmt.Sprintf("migr: %s on %s is holding a shadow copy of %s in sync, waiting for its cutover "+
			"to be confirmed: run `migr cutover --confirm %s --database %s`", e.Migration, e.Database, e.Table,
			e.Version, e.Database)
	case config.EventCutover:
		return fmt.Sprintf("migr: %s on %s cut over: the shadow copy of %s replaced the original", e.Migration,
			e.Database, e.Table)
	default:
		text := fmt.Sprintf("migr %s failed on %s (exit %d): %s", e.Command, e.Database, e.Code, e.Error)
		if e.Next != "" {
			text += "\nnext: " + e.Next
		}

		return text
	}
}

// payload renders the event as one webhook's format asks.
func payload(format config.WebhookFormat, e Event) ([]byte, error) {
	if format == config.WebhookJSON {
		return json.Marshal(e)
	}

	return json.Marshal(struct {
		Text string `json:"text"`
	}{Text: e.Text()})
}

// Notifier posts events to webhooks on a queue of its own, so a slow receiver never holds a run up.
type Notifier struct {
	// hooks are the receivers.
	hooks []config.Webhook
	// client posts to them, each delivery bounded by timeout.
	client *http.Client
	// log is where a failed delivery is reported, since nothing else may fail over one.
	log *slog.Logger
	// queue holds the events waiting to be posted.
	queue chan Event
	// done closes once the queue is drained.
	done chan struct{}
	// close stops taking events, once.
	close sync.Once
}

// New starts a notifier posting to the given webhooks, logging what it cannot deliver.
func New(hooks []config.Webhook, log *slog.Logger) *Notifier {
	n := &Notifier{hooks: hooks, client: &http.Client{Timeout: timeout}, log: log,
		queue: make(chan Event, pending), done: make(chan struct{})}

	go n.deliver()

	return n
}

// Send queues an event for every webhook that wants it, dropping it with a warning where the queue is full.
func (n *Notifier) Send(e Event) {
	if n == nil {
		return
	}

	select {
	case n.queue <- e:
	default:
		n.log.Warn("a notification was dropped: the webhooks are not keeping up", "event", e.Kind,
			"database", e.Database)
	}
}

// Close posts what is still queued, waiting at most until ctx ends, and takes nothing after.
func (n *Notifier) Close(ctx context.Context) {
	if n == nil {
		return
	}

	n.close.Do(func() { close(n.queue) })

	select {
	case <-n.done:
	case <-ctx.Done():
		n.log.Warn("notifications still queued were not posted before migr exited", "error", ctx.Err())
	}
}

// deliver posts each queued event to every webhook that wants it, until the queue closes.
func (n *Notifier) deliver() {
	defer close(n.done)

	for e := range n.queue {
		for _, hook := range n.hooks {
			if !hook.Wants(e.Kind) {
				continue
			}

			if err := n.post(hook, e); err != nil {
				n.log.Warn("a notification could not be posted; the run goes on", "event", e.Kind,
					"webhook", hook.URL.String(), "error", err)
			}
		}
	}
}

// post sends one event to one webhook, failing on anything but a 2xx answer.
func (n *Notifier) post(hook config.Webhook, e Event) error {
	body, err := payload(hook.Format, e)
	if err != nil {
		return fmt.Errorf("encoding the %s event: %w", e.Kind, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hook.URL.Reveal(), bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("building the request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "migr")

	resp, err := n.client.Do(req)
	if err != nil {
		return errors.New(strings.ReplaceAll(err.Error(), hook.URL.Reveal(), hook.URL.String()))
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		said, _ := io.ReadAll(io.LimitReader(resp.Body, 512))

		return fmt.Errorf("the webhook answered %s: %s", resp.Status, strings.TrimSpace(string(said)))
	}

	return nil
}

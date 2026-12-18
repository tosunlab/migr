package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tosunlab/migr/internal/config"
)

// receiver is a fake webhook that keeps every body posted to it, answering with the status it is given.
type receiver struct {
	mu     sync.Mutex
	bodies []string
	server *httptest.Server
}

// newReceiver starts a fake webhook answering status, stopped when the test ends.
func newReceiver(t *testing.T, status int) *receiver {
	t.Helper()

	r := &receiver{}
	r.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)

		r.mu.Lock()
		r.bodies = append(r.bodies, string(body))
		r.mu.Unlock()

		if req.Header.Get("Content-Type") != "application/json" {
			t.Errorf("posted as %q, want application/json", req.Header.Get("Content-Type"))
		}

		w.WriteHeader(status)
		_, _ = w.Write([]byte("no_team"))
	}))
	t.Cleanup(r.server.Close)

	return r
}

// posted returns every body the receiver was given.
func (r *receiver) posted() []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	return append([]string(nil), r.bodies...)
}

// hold is a hold event on one database.
func hold() Event {
	behind := int64(1500)

	return Event{Kind: config.EventHold, Database: "tenants/acme", Command: "up",
		Migration: "20261101T090000_index_orders.go", Version: "20261101T090000", Table: "orders",
		Behind: &behind, At: time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)}
}

func TestEveryWebhookIsPostedTheEventsItWantsInTheFormatItReads(t *testing.T) {
	slack, structured := newReceiver(t, http.StatusOK), newReceiver(t, http.StatusOK)

	n := New([]config.Webhook{
		{URL: config.Endpoint(slack.server.URL), Format: config.WebhookSlack, Events: []config.Event{config.EventHold}},
		{URL: config.Endpoint(structured.server.URL), Format: config.WebhookJSON, Events: config.Events()},
	}, slog.New(slog.DiscardHandler))

	n.Send(hold())
	n.Send(Event{Kind: config.EventFailure, Database: "default", Command: "up", Code: 4, Error: "drifted",
		Next: "find what changed"})
	n.Close(t.Context())

	got := slack.posted()
	if len(got) != 1 {
		t.Fatalf("the slack webhook was posted %d events, want only the hold it subscribes to: %q", len(got), got)
	}

	var text struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal([]byte(got[0]), &text); err != nil || !strings.Contains(text.Text,
		"migr cutover --confirm 20261101T090000 --database tenants/acme") {
		t.Errorf("the slack payload is %s (%v), want a text saying how to confirm the cutover", got[0], err)
	}

	got = structured.posted()
	if len(got) != 2 {
		t.Fatalf("the json webhook was posted %d events, want both", len(got))
	}

	var event Event
	if err := json.Unmarshal([]byte(got[0]), &event); err != nil || event.Kind != config.EventHold ||
		event.Table != "orders" || event.Behind == nil || *event.Behind != 1500 {
		t.Errorf("the json payload is %s (%v)", got[0], err)
	}

	if !strings.Contains(got[1], `"code":4`) || !strings.Contains(got[1], `"next":"find what changed"`) {
		t.Errorf("the failure carries no code or remedy: %s", got[1])
	}
}

func TestAWebhookThatRefusesIsLoggedAndHoldsNothingUp(t *testing.T) {
	refusing := newReceiver(t, http.StatusNotFound)

	var logged bytes.Buffer

	n := New([]config.Webhook{{URL: config.Endpoint(refusing.server.URL + "/services/T0/B0/secret-token"),
		Format: config.WebhookSlack, Events: config.Events()}}, slog.New(slog.NewTextHandler(&logged, nil)))

	n.Send(hold())
	n.Close(t.Context())

	if !strings.Contains(logged.String(), "could not be posted") || !strings.Contains(logged.String(), "404") {
		t.Errorf("a refused delivery was not reported:\n%s", logged.String())
	}

	if strings.Contains(logged.String(), "secret-token") {
		t.Errorf("the log names the webhook's token:\n%s", logged.String())
	}
}

func TestAnUnreachableWebhookNamesNoToken(t *testing.T) {
	var logged bytes.Buffer

	n := New([]config.Webhook{{URL: "http://127.0.0.1:1/services/T0/B0/secret-token", Format: config.WebhookJSON,
		Events: config.Events()}}, slog.New(slog.NewTextHandler(&logged, nil)))

	n.Send(hold())
	n.Close(t.Context())

	if !strings.Contains(logged.String(), "could not be posted") || strings.Contains(logged.String(), "secret-token") {
		t.Errorf("an unreachable webhook was logged as:\n%s", logged.String())
	}
}

func TestClosingWaitsNoLongerThanItIsGiven(t *testing.T) {
	release := make(chan struct{})
	stuck := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		<-release
	}))
	t.Cleanup(stuck.Close)
	t.Cleanup(func() { close(release) })

	n := New([]config.Webhook{{URL: config.Endpoint(stuck.URL), Format: config.WebhookSlack, Events: config.Events()}},
		slog.New(slog.DiscardHandler))
	n.Send(hold())

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()

	closed := make(chan struct{})

	go func() {
		defer close(closed)

		n.Close(ctx)
	}()

	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Error("closing waited past its deadline for a receiver that never answers")
	}
}

func TestANotifierNobodyConfiguredDoesNothing(t *testing.T) {
	var n *Notifier

	n.Send(hold())
	n.Close(t.Context())
}

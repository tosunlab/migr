//go:build integration

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// pgNotifyTable keeps this suite's runs apart from every other shadow suite's.
const pgNotifyTable = "migr_e2e_pg_notify_migrations"

// heard is a fake webhook keeping the kind of every event posted to it.
type heard struct {
	mu     sync.Mutex
	events []map[string]any
}

// kinds lists the kinds of event received, in the order they arrived.
func (h *heard) kinds() []string {
	h.mu.Lock()
	defer h.mu.Unlock()

	kinds := make([]string, 0, len(h.events))
	for _, e := range h.events {
		kinds = append(kinds, fmt.Sprint(e["event"]))
	}

	return kinds
}

// listening starts a fake webhook taking json events, stopped when the test ends.
func listening(t *testing.T) (*heard, string) {
	t.Helper()

	h := &heard{}
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		var event map[string]any
		if err := json.NewDecoder(req.Body).Decode(&event); err != nil {
			t.Errorf("the webhook was posted something that is not an event: %v", err)
		}

		h.mu.Lock()
		h.events = append(h.events, event)
		h.mu.Unlock()
	}))
	t.Cleanup(server.Close)

	return h, server.URL
}

// freeAddress finds a loopback port nothing listens on, for the run's metrics.
func freeAddress(t *testing.T) string {
	t.Helper()

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("finding a free port: %v", err)
	}

	addr := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatalf("freeing the port: %v", err)
	}

	return addr
}

// scrape reads the run's metrics, empty while it does not answer.
func scrape(addr string) string {
	resp, err := http.Get("http://" + addr + "/metrics")
	if err != nil {
		return ""
	}

	defer func() { _ = resp.Body.Close() }()

	body, _ := io.ReadAll(resp.Body)

	return string(body)
}

func TestAHoldOnPostgresIsPostedServedAsMetricsAndItsCutoverPostedOnceConfirmed(t *testing.T) {
	config := shadowProjectIn(t, "postgres", defaultDSN, pgNotifyTable)
	conn := pgSession(t, pgNotifyTable)
	receiver, url := listening(t)
	addr := freeAddress(t)

	body, err := os.ReadFile(config)
	if err != nil {
		t.Fatalf("reading migr.yaml: %v", err)
	}

	observed := string(body) + "notifications:\n  webhooks:\n    - url: " + url + "\n      format: json\n" +
		"metrics:\n  listen: " + addr + "\n"
	if err := os.WriteFile(config, []byte(observed), 0o600); err != nil {
		t.Fatalf("writing migr.yaml: %v", err)
	}

	t.Cleanup(func() {
		if err := migr(t, config, "resolve", "--rolled-back", "--reason", "a failed e2e case"); err != nil {
			t.Errorf("abandoning what a failed case left waiting: %v", err)
		}

		if err := migr(t, config, "down", "--step", "2"); err != nil {
			t.Errorf("leaving the server as this suite found it: %v", err)
		}

		retireLeft(t, conn)
	})

	held := startHolder(t, config)
	awaitReading(t, config, true, time.Time{}, 3*time.Minute)

	holding := `migr_shadow_holding{database="default",migration="` + shadowVersion

	var served string
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(250 * time.Millisecond) {
		if served = scrape(addr); strings.Contains(served, holding) && strings.Contains(served, "} 1\n") {
			break
		}
	}

	for _, want := range []string{holding, "migr_shadow_lag_seconds{", "migr_shadow_rows_copied{"} {
		if !strings.Contains(served, want) {
			t.Errorf("the holding run serves no %q:\n%s", want, served)
		}
	}

	if got := receiver.kinds(); len(got) != 1 || got[0] != "hold" {
		t.Errorf("while holding, the webhook was posted %v, want the hold", got)
	}

	migrOut(t, config, "cutover", "--confirm", shadowVersion)

	if code, out := held.exited(t, 2*time.Minute); code != 0 {
		t.Fatalf("the confirmed hold exited %d:\n%s", code, out)
	}

	if got := receiver.kinds(); len(got) != 2 || got[1] != "cutover" {
		t.Errorf("after the cutover, the webhook was posted %v, want the hold and then the cutover", got)
	}

	if after := scrape(addr); after != "" {
		t.Errorf("the endpoint still answers after migr exited:\n%s", after)
	}
}

package metrics

import (
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
)

func TestARegistryRendersPrometheusTextSortedAndEscaped(t *testing.T) {
	r := NewRegistry()

	r.Set(ShadowLag, 1.5, "tenants/globex", "20261101T090000_index_orders.go", "orders")
	r.Set(ShadowLag, 0.25, "tenants/acme", "20261101T090000_index_orders.go", `odd"name\`)
	r.Add(LockRetries, 1, "default", "m.sql")
	r.Add(LockRetries, 2, "default", "m.sql")
	r.Add(LockRetries, -5, "default", "m.sql")

	want := `# HELP migr_shadow_lag_seconds How far a shadow copy's change stream trailed the log at its last read, in seconds.
# TYPE migr_shadow_lag_seconds gauge
migr_shadow_lag_seconds{database="tenants/acme",migration="20261101T090000_index_orders.go",table="odd\"name\\"} 0.25
migr_shadow_lag_seconds{database="tenants/globex",migration="20261101T090000_index_orders.go",table="orders"} 1.5
# HELP migr_lock_retries_total Statements retried after giving up waiting for a lock.
# TYPE migr_lock_retries_total counter
migr_lock_retries_total{database="default",migration="m.sql"} 3
`

	if got := r.Render(); got != want {
		t.Errorf("rendered:\n%s\nwant:\n%s", got, want)
	}
}

func TestTheEndpointServesTheRegistryAtMetrics(t *testing.T) {
	r := NewRegistry()
	r.Set(ShadowHolding, 1, "default", "m.go", "orders")

	server, err := Serve(t.Context(), "127.0.0.1:0", r, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("Serve: %v", err)
	}

	t.Cleanup(func() { _ = server.Shutdown(t.Context()) })

	resp, err := http.Get("http://" + server.Addr() + "/metrics")
	if err != nil {
		t.Fatalf("scraping: %v", err)
	}

	defer func() { _ = resp.Body.Close() }()

	body, _ := io.ReadAll(resp.Body)

	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/plain; version=0.0.4") ||
		!strings.Contains(string(body), `migr_shadow_holding{database="default",migration="m.go",table="orders"} 1`) {
		t.Errorf("the endpoint served %q as %q", body, resp.Header.Get("Content-Type"))
	}
}

func TestAnAddressAlreadyTakenIsReported(t *testing.T) {
	first, err := Serve(t.Context(), "127.0.0.1:0", NewRegistry(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("Serve: %v", err)
	}

	t.Cleanup(func() { _ = first.Shutdown(t.Context()) })

	if _, err := Serve(t.Context(), first.Addr(), NewRegistry(), slog.New(slog.DiscardHandler)); err == nil {
		t.Error("a second server took an address the first one listens on")
	}
}

func TestRunsReportingAtOnceLoseNothing(t *testing.T) {
	r := NewRegistry()

	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() { r.Add(ChunksCommitted, 1, "default", "m.go", "orders") })
	}

	wg.Wait()

	if !strings.Contains(r.Render(), `} 50`) {
		t.Errorf("fifty chunks reported at once rendered as:\n%s", r.Render())
	}
}

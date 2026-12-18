package cli

import (
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tosunlab/migr/internal/config"
	"github.com/tosunlab/migr/internal/engine"
	"github.com/tosunlab/migr/internal/history"
	"github.com/tosunlab/migr/internal/metrics"
	"github.com/tosunlab/migr/internal/migration"
	"github.com/tosunlab/migr/internal/notify"
)

// webhookReceiver is a fake webhook keeping every event posted to it.
type webhookReceiver struct {
	mu     sync.Mutex
	events []notify.Event
	url    string
}

// receiving starts a fake webhook taking json events, stopped when the test ends.
func receiving(t *testing.T) *webhookReceiver {
	t.Helper()

	r := &webhookReceiver{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)

		var event notify.Event
		if err := json.Unmarshal(body, &event); err != nil {
			t.Errorf("the webhook was posted %q: %v", body, err)
		}

		r.mu.Lock()
		r.events = append(r.events, event)
		r.mu.Unlock()
	}))
	t.Cleanup(server.Close)
	r.url = server.URL

	return r
}

// kinds lists the kinds of event received, in the order they arrived.
func (r *webhookReceiver) kinds() []config.Event {
	r.mu.Lock()
	defer r.mu.Unlock()

	kinds := make([]config.Event, 0, len(r.events))
	for _, e := range r.events {
		kinds = append(kinds, e.Kind)
	}

	return kinds
}

// observing starts observers posting json events to a receiver and holding metrics, without listening anywhere.
func observing(t *testing.T, r *webhookReceiver) *observers {
	t.Helper()

	o := &observers{}
	o.start(&config.Config{Notifications: config.Notifications{Webhooks: []config.Webhook{{
		URL: config.Endpoint(r.url), Format: config.WebhookJSON, Events: config.Events()}}}},
		slog.New(slog.DiscardHandler), false)
	o.registry = metrics.NewRegistry()

	return o
}

// postingTo has a staged project's migr.yaml post every event to a receiver as json.
func postingTo(t *testing.T, dir string, r *webhookReceiver) {
	t.Helper()

	path := filepath.Join(dir, config.DefaultFilename)

	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading migr.yaml: %v", err)
	}

	write(t, path, string(body)+"notifications:\n  webhooks:\n    - url: "+r.url+"\n      format: json\n")
}

func TestAHeldRunPostsItsHoldAndItsCutoverThroughTheWholeCommand(t *testing.T) {
	r := receiving(t)
	dir, f, drivers := shadowedProject(t)
	f.captures, f.shadows, f.confirmAfter = true, true, 4
	postingTo(t, dir, r)

	if _, stderr, err := shadowed(t, dir, drivers, "up"); err != nil {
		t.Fatalf("up exited %d: %v\n%s", ExitCode(err), err, stderr)
	}

	got := r.kinds()
	if len(got) != 2 || got[0] != config.EventHold || got[1] != config.EventCutover {
		t.Fatalf("the webhook was posted %v, want the hold and then the cutover", got)
	}

	if hold := r.events[0]; hold.Database != config.DefaultDatabase || hold.Version != versionAt(0) ||
		hold.Table != "users" {
		t.Errorf("the hold was posted as %+v", hold)
	}
}

func TestADetachedHoldPostsItsHoldAndNoFailure(t *testing.T) {
	r := receiving(t)
	dir, f, drivers := shadowedProject(t)
	f.captures, f.shadows, f.killAt = true, true, 3
	postingTo(t, dir, r)

	if _, _, err := shadowed(t, dir, drivers, "up"); ExitCode(err) != ExitAwaiting {
		t.Fatalf("the detached run exited %d: %v", ExitCode(err), err)
	}

	if got := r.kinds(); len(got) != 1 || got[0] != config.EventHold {
		t.Errorf("a run left waiting for its cutover posted %v, want only its hold: exit 6 is not a failure", got)
	}
}

func TestAFailedRunPostsWhatFailedAndWhatToDoNext(t *testing.T) {
	r := receiving(t)
	dir, _, drivers := stagedRefused(t)
	postingTo(t, dir, r)

	_, _, err := runWith(t, dir, noon, drivers, "up")
	if err == nil {
		t.Fatal("up succeeded against a database refusing a statement")
	}

	if got := r.kinds(); len(got) != 1 || got[0] != config.EventFailure {
		t.Fatalf("the webhook was posted %v, want one failure", got)
	}

	failure := r.events[0]
	if failure.Database != config.DefaultDatabase || failure.Command != "up" || failure.Code != ExitCode(err) ||
		failure.Error != err.Error() || failure.Next == "" {
		t.Errorf("the failure was posted as %+v, want it to carry %q and its remedy", failure, err)
	}

}

func TestAGroupPostsOneFailurePerDatabaseThatFailedAndNoneOfItsOwn(t *testing.T) {
	r := receiving(t)
	dir, _, drivers := stagedTenantUnreachable(t)
	postingTo(t, dir, r)

	if _, _, err := runWith(t, dir, noon, drivers, "up", "--parallel", "1"); ExitCode(err) != ExitRuntime {
		t.Fatalf("the group exited %d: %v", ExitCode(err), err)
	}

	if got := r.kinds(); len(got) != 1 || got[0] != config.EventFailure || r.events[0].Database != "default/globex" {
		t.Errorf("the group posted %+v, want one failure naming default/globex", r.events)
	}
}

func TestOnlyACommandRunningMigrationsServesMetricsLeavingTheAddressToTheLongRun(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("taking a port: %v", err)
	}

	t.Cleanup(func() { _ = taken.Close() })

	dir, _, drivers := staged(t)
	path := filepath.Join(dir, config.DefaultFilename)
	write(t, path, projectConfig+"metrics:\n  listen: "+taken.Addr().String()+"\n")

	_, stderr, err := runWith(t, dir, noon, drivers, "status", "-v")
	if err != nil {
		t.Fatalf("status: %v", err)
	}

	if strings.Contains(stderr, "metrics") {
		t.Errorf("migr status reached for the metrics address a long run serves on:\n%s", stderr)
	}

	_, stderr, err = runWith(t, dir, noon, drivers, "up", "-v")
	if err != nil {
		t.Fatalf("up: %v", err)
	}

	if !strings.Contains(stderr, "metrics are not served, and the run goes on") {
		t.Errorf("migr up did not say its metrics address was taken:\n%s", stderr)
	}
}

func TestARunCountsTheLockRetriesItMadeWhereMetricsAreServed(t *testing.T) {
	dir, _, drivers := contending(t, 2)
	path := filepath.Join(dir, config.DefaultFilename)

	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading migr.yaml: %v", err)
	}

	write(t, path, string(body)+"metrics:\n  listen: 127.0.0.1:0\n")

	shared := &observers{}

	if _, stderr, err := runOptions(t, dir, &options{clock: ticking(noon), drivers: drivers, observe: shared,
		runtimes: runtimeRegistry(t, config.LanguageGo, config.LanguageTypeScript)}, "up"); err != nil {
		t.Fatalf("up: %v\n%s", err, stderr)
	}

	if got := shared.metrics().Render(); !strings.Contains(got, `migr_lock_retries_total{database="default",`+
		`migration="`+fileAt(1, "add_teams")+`"} 2`) {
		t.Errorf("a run that retried twice served:\n%s", got)
	}
}

// indexing is the migration a shadow-table hold in these tests runs.
var indexing = migration.Migration{Version: "20261101T090000", Name: "index_orders", Ext: ".go"}

func TestAHoldIsPostedOnceAndACutoverOnceWhateverARunReports(t *testing.T) {
	r := receiving(t)
	o := observing(t, r)
	report := o.shadowed("tenants/acme", false, func() time.Time { return noon })

	held := engine.ShadowProgress{Migration: indexing, Stage: history.StageSyncing, Table: "orders",
		Holding: true, Behind: 1500 * time.Millisecond, Copied: 10, Applied: 3}
	report(engine.ShadowProgress{Migration: indexing, Stage: history.StageCopying, Table: "orders", Copied: 5})
	report(held)
	report(held)

	if got := o.registry.Render(); !strings.Contains(got,
		`migr_shadow_holding{database="tenants/acme",migration="20261101T090000_index_orders.go",table="orders"} 1`) ||
		!strings.Contains(got, `migr_shadow_lag_seconds{database="tenants/acme",`+
			`migration="20261101T090000_index_orders.go",table="orders"} 1.5`) {
		t.Errorf("a hold is served as:\n%s", got)
	}

	report(engine.ShadowProgress{Migration: indexing, Stage: history.StageCutOver, Table: "orders"})
	report(engine.ShadowProgress{Migration: indexing, Stage: history.StageCutOver, Table: "orders"})
	o.close(nil)

	if got := r.kinds(); len(got) != 2 || got[0] != config.EventHold || got[1] != config.EventCutover {
		t.Fatalf("the webhook was posted %v, want one hold and one cutover", got)
	}

	hold := r.events[0]
	if hold.Database != "tenants/acme" || hold.Version != indexing.Version || hold.Table != "orders" ||
		hold.Behind == nil || *hold.Behind != 1500 || !hold.At.Equal(noon) {
		t.Errorf("the hold was posted as %+v", hold)
	}

	if got := o.registry.Render(); !strings.Contains(got, `table="orders"} 0`) {
		t.Errorf("a cut-over migration still reads as holding:\n%s", got)
	}
}

func TestAnUnattendedRunPostsNoHoldSinceNobodyIsAskedToConfirm(t *testing.T) {
	r := receiving(t)
	o := observing(t, r)
	report := o.shadowed("default", true, func() time.Time { return noon })

	report(engine.ShadowProgress{Migration: indexing, Stage: history.StageSyncing, Table: "orders", Holding: true})
	report(engine.ShadowProgress{Migration: indexing, Stage: history.StageCutOver, Table: "orders"})
	o.close(nil)

	if got := r.kinds(); len(got) != 1 || got[0] != config.EventCutover {
		t.Errorf("an unattended run posted %v, want only its cutover", got)
	}
}

func TestChunksAreCountedAsTheyCommitAResumedRunFromItsCheckpoint(t *testing.T) {
	o := &observers{registry: metrics.NewRegistry()}
	report := o.progressed("default")
	backfill := migration.Migration{Version: "20261101T090100", Name: "backfill_tier", Ext: ".go"}

	report(engine.Progress{Migration: backfill, Index: 1, Table: "accounts", Chunks: 4, Written: 4000, Resumed: true})
	report(engine.Progress{Migration: backfill, Index: 1, Table: "accounts", Chunks: 4, Written: 4000, Waiting: true})
	report(engine.Progress{Migration: backfill, Index: 1, Table: "accounts", Chunks: 5, Written: 4700, Done: true})

	got := o.registry.Render()
	for _, want := range []string{
		`migr_chunks_committed_total{database="default",migration="20261101T090100_backfill_tier.go",table="accounts"} 5`,
		`migr_chunk_rows_written_total{database="default",migration="20261101T090100_backfill_tier.go",table="accounts"} 4700`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("chunks are served as:\n%s\nwant %s", got, want)
		}
	}
}

func TestEveryLockRetryIsCountedWithItsBackoff(t *testing.T) {
	o := &observers{registry: metrics.NewRegistry()}
	report := o.retried("default")

	report(engine.Retry{Migration: indexing, Retry: 1, Wait: 250 * time.Millisecond})
	report(engine.Retry{Migration: indexing, Retry: 2, Wait: 500 * time.Millisecond})
	report(engine.Retry{History: true, Retry: 1, Wait: time.Second})

	got := o.registry.Render()
	for _, want := range []string{
		`migr_lock_retries_total{database="default",migration="20261101T090000_index_orders.go"} 2`,
		`migr_lock_backoff_seconds_total{database="default",migration="20261101T090000_index_orders.go"} 0.75`,
		`migr_lock_retries_total{database="default",migration="history"} 1`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("retries are served as:\n%s\nwant %s", got, want)
		}
	}
}

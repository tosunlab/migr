package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/tosunlab/migr/internal/config"
	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/engine"
	"github.com/tosunlab/migr/internal/history"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/migration"
	"github.com/tosunlab/migr/internal/remedy"
	"github.com/tosunlab/migr/internal/schema"
	"github.com/tosunlab/migr/internal/validate"
)

// devTemp is the --dev-url value asking the driver for a throwaway database it creates by itself.
const devTemp = "temp"

// devLeftRemedy is what to do about a replay that stopped on something other than a migration.
const devLeftRemedy = "the --dev-url database may hold part of the replay; drop what it holds, then run " +
	"migr validate --dev-url again, which releases any change stream the replay left on the server"

// devRemedy is what to do about a --dev-url database a replay cannot use.
const devRemedy = "point --dev-url at an empty database nothing else uses, on a server like the one you " +
	"deploy to; to reuse one a replay stopped part way in, drop what it holds, and the next replay releases " +
	"any change stream it left on the server"

// errDevNotDisposable refuses a --dev-url database that holds something, since a replay may destroy whatever it finds.
var errDevNotDisposable = errors.New("the --dev-url database is not empty, and a replay runs only into one " +
	"it may fill and empty")

// errDevGroup refuses a replay of a group, whose databases would all replay into the one --dev-url names.
var errDevGroup = errors.New("--dev-url replays into one database, and --database names a group")

// errDevNoSchema marks a --dev-url session that read no schema, which is not the same as an empty one.
var errDevNoSchema = errors.New("the session read no schema")

// errDevNoScratch refuses --dev-url temp where the driver needs a server to hold a database.
var errDevNoScratch = errors.New("--dev-url temp asks the driver for a throwaway database of its own, and " +
	"this driver needs a server for one")

// replay is what replaying every migration into a disposable database found, in the form --json reports it.
type replay struct {
	// Database is where the replay ran, its secret redacted.
	Database string `json:"database"`
	// Server is the version of the server it ran against, absent where it did not run.
	Server string `json:"server,omitempty"`
	// Applied is how many migrations it applied.
	Applied int `json:"applied"`
	// RolledBack is how many of those it rolled back, each returning the schema to what it was before.
	RolledBack int `json:"rolled_back"`
	// Skipped says why it did not run, absent where it did.
	Skipped string `json:"skipped,omitempty"`
	// Stopped is every half the replay did not reach once it stopped, which is not the same as one that passed.
	Stopped []unchecked `json:"stopped,omitempty"`
	// temporary reports a replay into a database deleted once it ended, which nothing needs to empty.
	temporary bool
	// left reports a replay that stopped with something still in the database, applied or between states.
	left bool
}

// step is one migration a replay applied, and the schema it found before applying it.
type step struct {
	// migration is the migration applied.
	migration migration.Migration
	// before is the schema the database held before it ran, which rolling it back must return to.
	before *schema.Snapshot
}

// replayer is one replay in progress: the session it runs through and what it has found.
type replayer struct {
	// s is the session on the --dev-url database.
	s *session
	// ordered is every migration in the order a run applies them, which names the one an unattributed failure stopped at.
	ordered []migration.Migration
	// summary is what the replay did.
	summary replay
	// problems are the migrations that failed a direction or left the schema changed.
	problems []fault
}

// unlessReplaying fans migr validate out except where it replays, since a replay needs one database's engine.
func unlessReplaying(cmd *cobra.Command) bool {
	dev, err := cmd.Flags().GetString("dev-url")

	return err == nil && dev == ""
}

// refuseGroupReplay refuses --dev-url where --database names a group, before anything loads.
func refuseGroupReplay(opts *options, devURL string) error {
	if devURL == "" || len(groupOf(opts)) < 2 {
		return nil
	}

	return NewExitError(ExitValidation, remedy.With(errDevGroup,
		"name the one database whose engine the replay runs on, with --database"))
}

// describeDev names where a replay runs, its secret redacted.
func describeDev(devURL string) string {
	if devURL == devTemp {
		return "a temporary database"
	}

	return config.Secret(devURL).String()
}

// withReplay replays every migration into the --dev-url database, adding what it finds to this report.
func (v *validation) withReplay(ctx context.Context, opts *options, t *target, found,
	ordered []migration.Migration, devURL string) error {
	if len(v.Problems) > 0 {
		v.Replay = &replay{Database: describeDev(devURL), Skipped: "the checks above found problems, which a " +
			"replay would only repeat"}

		return nil
	}

	r, err := replayInto(ctx, opts, t, found, ordered, devURL)
	if err != nil {
		return remedy.Fallback(err, devLeftRemedy)
	}

	v.Replay = &r.summary
	v.Problems = append(v.Problems, r.problems...)

	return nil
}

// replayInto applies every migration to a disposable database one at a time, then rolls each back, comparing schemas.
func replayInto(ctx context.Context, opts *options, t *target, found, ordered []migration.Migration,
	devURL string) (r *replayer, err error) {
	dev, dir, err := t.disposable(opts, devURL)
	if err != nil {
		return nil, err
	}

	defer func() { err = errors.Join(err, removeScratch(dir)) }()

	s, err := dev.connect(ctx, opts)
	if err != nil {
		return nil, remedy.With(fmt.Errorf("connecting to the --dev-url database: %w", err), devRemedy)
	}

	defer func() { err = errors.Join(err, s.close(context.WithoutCancel(ctx))) }()

	if err := s.attach(ctx, dev, opts, found, engine.Steps(1)); err != nil {
		return nil, err
	}

	s.options.Allow = engine.Allowance{All: true}

	start, err := s.emptied(ctx)
	if err != nil {
		return nil, err
	}

	r = &replayer{s: s, ordered: ordered, summary: replay{Database: describeDev(devURL),
		Server: s.conn.ServerVersion(), temporary: devURL == devTemp}}

	applied, err := r.up(ctx, start)
	if err != nil {
		return nil, err
	}

	return r, r.down(ctx, applied)
}

// removeScratch deletes the directory a throwaway database lived in, and nothing where none was made.
func removeScratch(dir string) error {
	if dir == "" {
		return nil
	}

	return os.RemoveAll(dir)
}

// disposable returns this target pointed at the database --dev-url names, and the directory a throwaway one lives in.
func (t *target) disposable(opts *options, devURL string) (*target, string, error) {
	dev := *t
	dev.scratch = true
	dev.db.Replicas, dev.db.Tenants = nil, nil
	dev.db.DSN = config.Secret(devURL)

	if devURL != devTemp {
		return &dev, "", nil
	}

	d, err := t.compiler(opts)
	if err != nil {
		return nil, "", err
	}

	scratcher, scratches := driver.As[driver.Scratcher](d)
	if !scratches {
		return nil, "", NewExitError(ExitValidation, remedy.With(fmt.Errorf("%w: %s", errDevNoScratch,
			t.db.Driver), "pass --dev-url the DSN of an empty database on a server like the one you deploy to"))
	}

	dir, err := os.MkdirTemp("", "migr-replay-")
	if err != nil {
		return nil, "", fmt.Errorf("making a directory for the temporary database: %w", err)
	}

	dev.db.DSN = config.Secret(scratcher.ScratchDSN(dir))

	return &dev, dir, nil
}

// emptied reads the schema a replay starts from, refusing a database holding anything or with a migration applied.
func (s *session) emptied(ctx context.Context) (*schema.Snapshot, error) {
	start, err := s.introspected(ctx)
	if err != nil {
		return nil, err
	}

	if !start.Empty() {
		return nil, remedy.With(fmt.Errorf("%w; it holds\n%s", errDevNotDisposable, schema.Render(*start)),
			devRemedy)
	}

	log, err := s.log(ctx)
	if err != nil {
		return nil, err
	}

	if applied := stillApplied(log.Runs()); len(applied) > 0 {
		return nil, remedy.With(fmt.Errorf("%w; its history has %s applied", errDevNotDisposable,
			strings.Join(applied, ", ")), devRemedy)
	}

	return start, nil
}

// stillApplied names every version a run left applied or between states, a failed run having changed nothing.
func stillApplied(runs []history.Record) []string {
	last := make(map[string]history.Record, len(runs))
	for _, run := range runs {
		if run.Outcome != history.Failed {
			last[run.Version] = run
		}
	}

	applied := make([]string, 0, len(last))

	for version, run := range last {
		if run.Direction == ir.Up || run.Outcome == history.Dirty {
			applied = append(applied, version)
		}
	}

	slices.Sort(applied)

	return applied
}

// up applies one migration at a time, each under a release of its own so every step of a phased change runs.
func (r *replayer) up(ctx context.Context, before *schema.Snapshot) ([]step, error) {
	applied := make([]step, 0, len(r.ordered))

	for len(applied) < len(r.ordered) {
		r.s.options.Scope, r.s.options.Release = engine.Steps(1), fmt.Sprintf("replay-%d", len(applied)+1)

		result, err := r.s.run(ctx, ir.Up)
		if err != nil {
			if aborted(ctx, err) {
				return nil, err
			}

			r.fail(err, ir.Up, r.ordered[len(applied)])

			return applied, nil
		}

		if len(result.Runs) == 0 {
			r.unreached(result.Held, r.ordered[len(applied)])

			return applied, nil
		}

		after, err := r.settled(ctx)
		if err != nil {
			return nil, err
		}

		applied = append(applied, step{migration: result.Runs[0].Migration, before: before})
		r.summary.Applied++
		before = after
	}

	return applied, nil
}

// down rolls back one migration at a time, newest first, holding each to the schema it found.
func (r *replayer) down(ctx context.Context, applied []step) error {
	for i := len(applied) - 1; i >= 0; i-- {
		r.s.options.Scope = engine.Steps(1)

		if _, err := r.s.run(ctx, ir.Down); err != nil {
			if aborted(ctx, err) {
				return err
			}

			r.failDown(err, applied[:i+1])

			return nil
		}

		after, err := r.settled(ctx)
		if err != nil {
			return err
		}

		if !after.Equal(*applied[i].before) {
			r.problems = append(r.problems, r.fault(applied[i].migration, ir.Down, "",
				describeResidue(*applied[i].before, *after)))
			r.summary.left = true
			r.stop(applied[:i], "the replay stopped at "+applied[i].migration.Filename())

			return nil
		}

		r.summary.RolledBack++
	}

	return nil
}

// aborted reports an error the surroundings caused rather than a migration: an interrupt, or a lock that never came.
func aborted(ctx context.Context, err error) bool {
	return ctx.Err() != nil || ExitCode(err) == ExitLock
}

// failDown reports a rollback that failed, or stops at one the replay was never going to make.
func (r *replayer) failDown(err error, pending []step) {
	at := pending[len(pending)-1].migration

	var between *engine.DirtyStateError
	if errors.As(err, &between) {
		r.stop(pending, describeVersion(between.Migration, between.Version)+" was left between states")

		return
	}

	if errors.Is(err, engine.ErrDeclaredIrreversible) {
		r.stop(pending, at.Filename()+" declares that it cannot be undone")

		return
	}

	r.fail(err, ir.Down, at)
	r.stop(pending[:len(pending)-1], "the replay stopped at "+at.Filename())
}

// describeVersion names a migration by its file, or by its version where no file was found for it.
func describeVersion(m migration.Migration, version string) string {
	if m.Name == "" {
		return version
	}

	return m.Filename()
}

// settled drops every original a cutover kept, which migr retire would, then reads the schema.
func (r *replayer) settled(ctx context.Context) (*schema.Snapshot, error) {
	states, err := history.ReadShadows(ctx, reader(r.s.conn))
	if err != nil {
		return nil, err
	}

	for _, state := range states {
		if state.Stage != history.StageCutOver {
			continue
		}

		if _, err := engine.Retire(ctx, r.s.conn, r.s.options, engine.Retirement{Version: state.Version}); err != nil {
			return nil, fmt.Errorf("dropping the original %s's cutover kept: %w", state.Version, err)
		}
	}

	return r.s.introspected(ctx)
}

// introspected reads the --dev-url database's schema, refusing a session that read none.
func (s *session) introspected(ctx context.Context) (*schema.Snapshot, error) {
	snapshot, err := s.conn.Introspect(ctx)
	if err == nil && snapshot == nil {
		err = errDevNoSchema
	}

	if err != nil {
		return nil, fmt.Errorf("reading the --dev-url database's schema: %w", err)
	}

	return snapshot, nil
}

// fail records a direction that failed, against the migration the error names or the one the replay was at.
func (r *replayer) fail(err error, dir ir.Direction, at migration.Migration) {
	cause, kind, between := err, ir.Kind(""), ""

	var failed *engine.MigrationError
	if errors.As(err, &failed) {
		at, cause, kind = failed.Migration, failed.Err, kindOf(failed.Operation)
	}

	var became *engine.DirtyError
	if errors.As(cause, &became) {
		r.summary.left = true
		between = fmt.Sprintf("; statements 1 through %d stayed applied, leaving the database between states",
			became.LastStatement)

		if became.Err != nil {
			cause = became.Err
		}
	}

	r.problems = append(r.problems, r.fault(at, dir, kind, describeReplayFailure(dir, kind)+cause.Error()+between))
}

// unreached fails the step a replay could not run, which a release of its own per step should always let through.
func (r *replayer) unreached(held *engine.Held, next migration.Migration) {
	if held == nil {
		r.problems = append(r.problems, r.fault(next, ir.Up, "", "the replay found nothing pending to apply here"))

		return
	}

	r.problems = append(r.problems, r.fault(held.Migration, ir.Up, "", "the replay could not reach it: "+
		held.Reason))
}

// stop records every applied migration the replay did not roll back, saying why.
func (r *replayer) stop(pending []step, why string) {
	for i := len(pending) - 1; i >= 0; i-- {
		m := pending[i].migration
		r.summary.Stopped = append(r.summary.Stopped, unchecked{Version: m.Version, File: m.Filename(),
			Direction: ir.Down, Reason: "not rolled back: " + why})
		r.summary.left = true
	}
}

// fault is one problem a replay found with one migration.
func (r *replayer) fault(m migration.Migration, dir ir.Direction, kind ir.Kind, detail string) fault {
	return fault{Version: m.Version, File: m.Filename(), Check: validate.CheckReplay, Direction: dir, Kind: kind,
		Detail: detail}
}

// describeReplayFailure leads what a failed direction says, naming the operation where one failed.
func describeReplayFailure(dir ir.Direction, kind ir.Kind) string {
	verb := "applying it"
	if dir == ir.Down {
		verb = "rolling it back"
	}

	if kind != "" {
		return fmt.Sprintf("%s failed at %s: ", verb, kind)
	}

	return verb + " failed: "
}

// describeResidue says how a rollback left the schema different from before its migration ran.
func describeResidue(before, after schema.Snapshot) string {
	lost, left := schema.Changes(schema.Render(before), schema.Render(after))

	parts := []string{"rolling it back did not return the schema to what it was before it ran"}

	if len(left) > 0 {
		parts = append(parts, "it left "+compacted(left))
	}

	if len(lost) > 0 {
		parts = append(parts, "it did not restore "+compacted(lost))
	}

	return strings.Join(parts, "; ")
}

// compacted joins rendered lines into one, each line's column padding collapsed.
func compacted(lines []string) string {
	joined := make([]string, 0, len(lines))
	for _, line := range lines {
		joined = append(joined, strings.Join(strings.Fields(line), " "))
	}

	return strings.Join(joined, "; ")
}

// describe says what a replay did, or why it did not run, and what the --dev-url database still holds.
func (r *replay) describe() string {
	if r.Skipped != "" {
		return fmt.Sprintf("Nothing was replayed into %s: %s.", r.Database, r.Skipped)
	}

	server := ""
	if r.Server != "" {
		server = " (server " + r.Server + ")"
	}

	said := fmt.Sprintf("Replayed into %s%s: %s applied and %d rolled back, each rollback held to the schema "+
		"its migration found.", r.Database, server, describeMigrations(r.Applied), r.RolledBack)

	if r.kept() {
		said += " The database keeps what the replay did not roll back: drop what it holds before replaying again."
	}

	return said
}

// writeStopped lists every half the replay did not reach, one line each, the way a rendering prefixes them.
func (r *replay) writeStopped(b *strings.Builder, prefix string) {
	for _, stopped := range r.Stopped {
		fmt.Fprintf(b, "%s%s %s: %s\n", prefix, stopped.File, stopped.where(), stopped.Reason)
	}
}

// ran reports whether a replay opened the --dev-url database at all.
func (r *replay) ran() bool {
	return r != nil && r.Skipped == ""
}

// kept reports whether the --dev-url database still holds part of a replay, which a deleted temporary one never does.
func (r *replay) kept() bool {
	return r.ran() && !r.temporary && r.left
}

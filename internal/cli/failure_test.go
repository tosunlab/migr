package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/tosunlab/migr/internal/checksum"
	"github.com/tosunlab/migr/internal/config"
	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/engine"
	"github.com/tosunlab/migr/internal/history"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/migration"
	"github.com/tosunlab/migr/internal/runtime"
	"github.com/tosunlab/migr/internal/schema"
)

// coded is one way a command ends, and the exit code CLAUDE.md §5 documents for that ending.
type coded struct {
	// name says what happened, since a code on its own does not.
	name string
	// command is the subcommand it runs, which is what this matrix is held complete against.
	command string
	// args is the rest of the command line, the subcommand excluded.
	args []string
	// stage puts a project into the state this case needs and hands back what runs against it.
	stage func(t *testing.T) (string, *fake, *driver.Registry)
	// want is the exit code §5 documents for this ending.
	want int
	// scripted reports a case a runtime actually answers for, not one whose adapter will not start.
	scripted bool
	// declares is what that runtime has its migrations declare, nothing for the default.
	declares string
	// act is what that runtime plays, actTypes where it is empty.
	act string
}

// codes is every ending this build can produce, keyed by the command that produces it.
//
// It is one table rather than one test per case because §5 documents the codes as a set: the
// question is not whether up exits 4, it is whether every command agrees about what each code
// means. TestEveryCommandIsInTheExitCodeMatrix keeps it from going stale.
var codes = []coded{
	{name: "version", command: "version", stage: staged, want: ExitOK},
	{name: "config", command: "config", stage: staged, want: ExitOK},
	{
		name: "a config file that is not there", command: "config",
		args: []string{"--config", "absent.yaml"}, stage: staged, want: ExitValidation,
	},
	{name: "init in an empty directory", command: "init", stage: stagedEmpty, want: ExitOK},
	{name: "init over a config already there", command: "init", stage: staged, want: ExitRuntime},
	{
		name: "create", command: "create", args: []string{"add_repos"},
		stage: stagedFresh, want: ExitOK,
	},
	{
		name: "a name the grammar refuses", command: "create", args: []string{"add-repos"},
		stage: stagedFresh, want: ExitValidation,
	},
	{
		name: "a version another file already claims", command: "create",
		args: []string{"add_users"}, stage: staged, want: ExitRuntime,
	},
	{name: "up", command: "up", stage: staged, want: ExitOK},
	{name: "a group of databases, every one migrated", command: "up",
		args: []string{"--parallel", "1"}, stage: stagedTenants, want: ExitOK},
	{name: "a group of databases, one of them unreachable", command: "up",
		args: []string{"--parallel", "1"}, stage: stagedTenantUnreachable, want: ExitRuntime},
	{name: "a plan in a rendering nothing writes", command: "plan", args: []string{"--format", "html"},
		stage: staged, want: ExitValidation},
	{name: "a plan asked for JSON and Markdown at once", command: "plan",
		args: []string{"--json", "--format", "markdown"}, stage: staged, want: ExitValidation},
	{name: "a validation in a rendering nothing writes", command: "validate",
		args: []string{"--format", "html"}, stage: staged, want: ExitValidation},
	{name: "a group of databases run none at a time", command: "up",
		args: []string{"--parallel", "0"}, stage: stagedTenants, want: ExitValidation},
	{name: "a command that acts on one database, pointed at a group", command: "baseline",
		stage: stagedTenants, want: ExitValidation},
	{name: "a step count naming nothing", command: "up", args: []string{"--step", "-1"},
		stage: staged, want: ExitValidation},
	{name: "a step count of zero", command: "up", args: []string{"--step", "0"},
		stage: staged, want: ExitValidation},
	{name: "a blank version to stop at", command: "up", args: []string{"--to", ""},
		stage: staged, want: ExitValidation},
	{name: "a version to stop at that nothing carries", command: "up",
		args: []string{"--to", "20990101T000000"}, stage: staged, want: ExitValidation},
	{name: "--step with --to", command: "up", args: []string{"--step", "1", "--to", versionAt(0)},
		stage: staged, want: ExitValidation},
	{name: "a runtime that will not start", command: "up", stage: stagedGo, want: ExitRuntime},
	{name: "a migration nothing here reads", command: "up", stage: stagedUnroutable,
		want: ExitValidation},
	{name: "a filename the grammar refuses", command: "up", stage: stagedUnnamed,
		want: ExitValidation},
	{name: "a README in the migrations directory", command: "up", stage: stagedReadme,
		want: ExitValidation},
	{name: "a migrations directory that is not there", command: "up", stage: stagedNoDirectory,
		want: ExitRuntime},
	{name: "a migration file that will not open", command: "up", stage: stagedUnreadable,
		want: ExitRuntime},
	{name: "a database left between states", command: "up", stage: stagedDirty, want: ExitRuntime},
	{name: "the migration lock", command: "up", stage: stagedLocked, want: ExitLock},
	{name: "a table lock still held after every retry", command: "up", stage: stagedContended,
		want: ExitLock},
	{name: "a statement past safety.statement_timeout", command: "up", stage: stagedSlowStatement,
		want: ExitRuntime},
	{name: "a migration past safety.migration_timeout while backing off from a lock", command: "up",
		stage: stagedSlowMigration, want: ExitLock},
	{name: "the migration lock, on a dry run", command: "up", args: []string{"--dry-run"},
		stage: stagedLocked, want: ExitLock},
	{name: "a step count naming nothing, on a dry run", command: "up",
		args: []string{"--dry-run", "--step", "-1"}, stage: staged, want: ExitValidation},
	{name: "a migration edited after it was applied", command: "up", stage: stagedDrifted,
		want: ExitDrift},
	{name: "a step waiting for a later release", command: "up", args: []string{"--release", "r1"},
		stage: stepping, declares: declaresSteps, want: ExitOK},
	{name: "a step of a change across deploys, with no release", command: "up", stage: stepping,
		declares: declaresSteps, want: ExitValidation},
	{name: "a step waiting on one nothing declares", command: "up", args: []string{"--release", "r1"},
		stage: stepping, declares: declaresStrayStep, want: ExitValidation},
	{name: "down", command: "down", stage: stagedApplied, want: ExitOK},
	{name: "a step count of zero", command: "down", args: []string{"--step", "0"},
		stage: stagedApplied, want: ExitValidation},
	{name: "a blank version to stop at", command: "down", args: []string{"--to", ""},
		stage: stagedApplied, want: ExitValidation},
	{name: "a version this database does not carry", command: "down",
		args: []string{"--to", versionAt(0)}, stage: staged, want: ExitRuntime},
	{name: "a migration declared irreversible", command: "down", stage: stagedIrreversible,
		want: ExitRuntime},
	{name: "the migration lock", command: "down", stage: stagedLocked, want: ExitLock},
	{name: "a table lock still held after every retry", command: "down",
		stage: stagedContendedDown, want: ExitLock},
	{name: "status over a database in every state", command: "status", stage: everyState,
		want: ExitOK},
	{name: "a migrations directory that is not there", command: "status", stage: stagedNoDirectory,
		want: ExitRuntime},
	{name: "history over a database in every state", command: "history", stage: everyState,
		want: ExitOK},
	{name: "plan", command: "plan", stage: staged, want: ExitOK},
	{name: "--step with --to", command: "plan", args: []string{"--step", "1", "--to", versionAt(0)},
		stage: staged, want: ExitValidation},
	{name: "a step count naming nothing", command: "plan", args: []string{"--step", "-1"},
		stage: staged, want: ExitValidation},
	{name: "a step count of zero", command: "plan", args: []string{"--step", "0"},
		stage: staged, want: ExitValidation},
	{name: "a blank version to stop at", command: "plan", args: []string{"--to", ""},
		stage: staged, want: ExitValidation},
	{name: "the migration lock", command: "plan", stage: stagedLocked, want: ExitLock},
	{name: "an operation over safety.max_lock_impact", command: "plan",
		args: []string{"--require-safe"}, stage: stagedCostly, want: ExitLockImpact},
	{name: "a migration nothing permits", command: "up", stage: stagedUnpermitted,
		want: ExitValidation},
	{name: "an operation this server cannot perform", command: "up", stage: stagedDeclined,
		want: ExitRuntime},
	{name: "validate", command: "validate", stage: staged, want: ExitOK},
	{name: "a migration nothing permits", command: "validate", stage: stagedUnpermitted,
		want: ExitValidation},
	{name: "an operation this server cannot perform", command: "validate",
		args: []string{"--connect"}, stage: stagedDeclined, want: ExitValidation},
	{name: "a database that cannot be reached", command: "validate",
		args: []string{"--connect"}, stage: stagedUnreachable, want: ExitRuntime},
	{name: "an operation over safety.max_lock_impact", command: "validate",
		args: []string{"--require-safe"}, stage: stagedCostly, want: ExitLockImpact},
	{name: "a rule this build does not ship", command: "validate", stage: stagedUnknownRule,
		want: ExitValidation},
	{name: "a config value that will not decode", command: "up", stage: stagedUndecodable,
		want: ExitValidation},
	{name: "a migration nothing can undo", command: "validate", stage: stagedOneWay,
		want: ExitValidation},
	{name: "a replay into an empty dev database", command: "validate",
		args: []string{"--dev-url", devDSN}, stage: stagedDev, want: ExitOK},
	{name: "a replay a statement fails", command: "validate",
		args: []string{"--dev-url", devDSN}, stage: stagedDevRefused, want: ExitValidation},
	{name: "a replay waiting on a lock past every retry", command: "validate",
		args: []string{"--dev-url", devDSN}, stage: stagedDevContended, want: ExitLock},
	{name: "a replay into a dev database holding something", command: "validate",
		args: []string{"--dev-url", devDSN}, stage: stagedDevApplied, want: ExitRuntime},
	{name: "a replay into a dev database that cannot be reached", command: "validate",
		args: []string{"--dev-url", devDSN}, stage: stagedUnreachable, want: ExitRuntime},
	{name: "a replay of a group of databases", command: "validate",
		args: []string{"--dev-url", devDSN}, stage: stagedTenants, want: ExitValidation},
	{name: "a temporary replay on a driver that needs a server", command: "validate",
		args: []string{"--dev-url", "temp"}, stage: staged, want: ExitValidation},
	{name: "resolve over a database with nothing between states", command: "resolve",
		args: []string{"--resume"}, stage: stagedApplied, want: ExitOK},
	{name: "a database with no migration history at all", command: "resolve",
		args: []string{"--resume"}, stage: staged, want: ExitRuntime},
	{name: "no repair at all", command: "resolve", stage: stagedDirty, want: ExitValidation},
	{name: "two repairs at once", command: "resolve",
		args: []string{"--resume", "--applied"}, stage: stagedDirty, want: ExitValidation},
	{name: "an asserted repair with no reason", command: "resolve", args: []string{"--applied"},
		stage: stagedDirty, want: ExitValidation},
	{name: "the migration lock", command: "resolve", args: []string{"--resume"},
		stage: stagedLocked, want: ExitLock},
	{name: "a migration edited since the run that stopped", command: "resolve",
		args: []string{"--resume"}, stage: stoppedAndEdited, want: ExitDrift},
	{name: "resuming a step of a change across deploys, with no release", command: "resolve",
		args: []string{"--resume"}, stage: steppingStopped, declares: declaresSteps, want: ExitValidation},
	{name: "a language nothing writes a generated migration in", command: "diff",
		stage: stagedApplied, want: ExitValidation},
	{name: "a diff over a database with migrations still to run", command: "diff",
		stage: pendingGoProjectAfterNoon, want: ExitRuntime, scripted: true},
	{name: "a name the filename grammar refuses", command: "diff", args: []string{"Not-A-Name"},
		stage: appliedGoProjectAfterNoon, want: ExitValidation, scripted: true},
	{name: "the migration lock a diff takes to read", command: "diff",
		stage: lockedGoProject, want: ExitLock, scripted: true},
	{name: "a drift check over a database the migrations describe", command: "diff", args: []string{"--check"},
		stage: appliedGoProjectAfterNoon, want: ExitOK, scripted: true},
	{name: "a drift check over a database that drifted", command: "diff", args: []string{"--check"},
		stage: driftedGoProjectAfterNoon, want: ExitDrift, scripted: true},
	{name: "a drift check given a name to write", command: "diff", args: []string{"--check", "add_users"},
		stage: appliedGoProjectAfterNoon, want: ExitValidation, scripted: true},
	{name: "a drift check over a database with migrations still to run", command: "diff",
		args: []string{"--check"}, stage: pendingGoProjectAfterNoon, want: ExitRuntime, scripted: true},
	{name: "the migration lock a drift check takes to read", command: "diff", args: []string{"--check"},
		stage: lockedGoProject, want: ExitLock, scripted: true},
	{name: "a drift check over migrations whose schema cannot be read off them", command: "diff",
		args: []string{"--check"}, stage: stagedApplied, want: ExitValidation},
	{name: "a diff from the declared schema", command: "diff", args: []string{"--from-schema"},
		stage: declaringProject, want: ExitOK, scripted: true, act: actDeclaresMore},
	{name: "a check against a declared schema the migrations describe", command: "diff",
		args: []string{"--from-schema", "--check"}, stage: declaringProject, want: ExitOK, scripted: true},
	{name: "a check against a declared schema the migrations do not describe yet", command: "diff",
		args: []string{"--from-schema", "--check"}, stage: declaringProject, want: ExitDrift, scripted: true,
		act: actDeclaresMore},
	{name: "a diff from a schema directory that is not there", command: "diff", args: []string{"--from-schema"},
		stage: undeclaredProject, want: ExitValidation, scripted: true},
	{name: "a declared schema that drops something", command: "diff", args: []string{"--from-schema"},
		stage: declaringProject, want: ExitValidation, scripted: true, act: actDeclaresChange},
	{name: "a schema directory that declares nothing", command: "diff", args: []string{"--from-schema"},
		stage: declaringProject, want: ExitValidation, scripted: true, act: actDeclaresNothing},
	{name: "a schema directory holding a migration", command: "diff", args: []string{"--from-schema"},
		stage: misplacedProject, want: ExitValidation, scripted: true},
	{name: "an SDK that predates declared schemas", command: "diff", args: []string{"--from-schema"},
		stage: declaringProject, want: ExitValidation, scripted: true, act: actPredatesSchemas},
	{name: "a declared schema in a language that declares none", command: "diff",
		args: []string{"--from-schema", "--check"}, stage: stagedApplied, want: ExitValidation},
	{name: "baseline", command: "baseline", stage: baselineProject, want: ExitOK, scripted: true},
	{name: "a baseline of a project that already has migrations", command: "baseline",
		stage: appliedGoProjectAfterNoon, want: ExitValidation, scripted: true},
	{name: "a language nothing writes a baseline in", command: "baseline", stage: emptySQLProject,
		want: ExitValidation},
	{name: "a baseline of a database migr already records", command: "baseline",
		stage: recordedWithoutMigrations, want: ExitRuntime, scripted: true},
	{name: "a baseline of a database holding nothing", command: "baseline", stage: emptyDatabase,
		want: ExitRuntime, scripted: true},
	{name: "a baseline of a database holding what no operation expresses", command: "baseline",
		stage: inexpressibleDatabase, want: ExitRuntime, scripted: true},
	{name: "a baseline whose migration does not rebuild the database", command: "baseline",
		stage: misdescribedDatabase, want: ExitRuntime, scripted: true},
	{name: "the migration lock a baseline records under", command: "baseline", stage: lockedBaseline,
		want: ExitLock, scripted: true},
	{name: "squash", command: "squash", args: []string{"--to", versionAt(2)}, stage: threeApplied, want: ExitOK,
		scripted: true, act: actTables},
	{name: "a squash with no --to", command: "squash", stage: threeApplied, want: ExitValidation,
		scripted: true, act: actTables},
	{name: "a squash to a version no migration carries", command: "squash", args: []string{"--to", strayVersion},
		stage: threeApplied, want: ExitValidation, scripted: true, act: actTables},
	{name: "a squash of one migration", command: "squash", args: []string{"--to", versionAt(0)},
		stage: oneApplied, want: ExitValidation, scripted: true, act: actTables},
	{name: "a squash whose version the next migration carries", command: "squash",
		args: []string{"--to", versionAt(1)}, stage: threeApplied, want: ExitValidation, scripted: true,
		act: actTables},
	{name: "a squash of migrations whose effect migr cannot read", command: "squash",
		args: []string{"--to", versionAt(2)}, stage: threeApplied, want: ExitValidation, scripted: true,
		act: actEmits},
	{name: "a language nothing writes a squash in", command: "squash", args: []string{"--to", versionAt(1)},
		stage: stagedApplied, want: ExitValidation},
	{name: "a squash that does not rebuild what it folds in", command: "squash",
		args: []string{"--to", versionAt(2)}, stage: threeApplied, want: ExitRuntime, scripted: true,
		act: actTablesShort},
	{name: "an up over a database partway through what a squash folds in", command: "up",
		stage: partlySquashed, want: ExitRuntime, scripted: true, act: actTables},
	{name: "a rollback over a database partway through what a squash folds in", command: "down",
		stage: partlySquashed, want: ExitRuntime, scripted: true, act: actTables},
	{name: "a status over a database partway through what a squash folds in", command: "status",
		stage: partlySquashed, want: ExitOK, scripted: true, act: actTables},
	{name: "seed", command: "seed", stage: stagedSeedable, want: ExitOK},
	{name: "a seed run over migrations still to run", command: "seed", stage: seededProject,
		want: ExitRuntime},
	{name: "a seeds directory no environment runs", command: "seed", stage: stagedStraySeeds,
		want: ExitValidation},
	{name: "both selectors at once", command: "seed", args: []string{"--step", "1", "--to", noonVersion},
		stage: stagedSeedable, want: ExitValidation},
	{name: "a step count of zero", command: "seed", args: []string{"--step", "0"},
		stage: stagedSeedable, want: ExitValidation},
	{name: "a blank version to stop at", command: "seed", args: []string{"--to", ""},
		stage: stagedSeedable, want: ExitValidation},
	{name: "the migration lock a seed run takes", command: "seed", stage: stagedSeedLocked,
		want: ExitLock},
	{name: "a seed edited since it ran", command: "seed", stage: stagedSeedDrifted,
		want: ExitDrift},
	{name: "seed status", command: "seed status", stage: stagedSeedable, want: ExitOK},
	{name: "seed status over a dirty and a drifted seed", command: "seed status",
		stage: stagedSeedDirty, want: ExitOK},
	{name: "seed status with no seeds directory", command: "seed status",
		stage: stagedSeedless, want: ExitRuntime},
	{name: "seed status naming a directory no environment runs", command: "seed status",
		stage: stagedStraySeeds, want: ExitValidation},
	{name: "seed history", command: "seed history", stage: stagedSeeded, want: ExitOK},
	{name: "seed history over a database that will not answer", command: "seed history",
		stage: stagedUnreachable, want: ExitRuntime},
	{name: "seed down", command: "seed down", stage: stagedSeeded, want: ExitOK},
	{name: "seed down over migrations still to run", command: "seed down",
		stage: seededProject, want: ExitRuntime},
	{name: "seed down over a seed that declares it cannot be undone", command: "seed down",
		stage: stagedSeededOneWay, want: ExitRuntime},
	{name: "seed down given both selectors", command: "seed down",
		args: []string{"--step", "1", "--to", noonVersion}, stage: stagedSeeded,
		want: ExitValidation},
	{name: "seed down given a step count of zero", command: "seed down",
		args: []string{"--step", "0"}, stage: stagedSeeded, want: ExitValidation},
	{name: "seed down given a blank version to stop at", command: "seed down",
		args: []string{"--to", ""}, stage: stagedSeeded, want: ExitValidation},
	{name: "the migration lock a seed rollback takes", command: "seed down",
		stage: stagedSeedLocked, want: ExitLock},
	{name: "seed down over a seed edited since it ran", command: "seed down",
		stage: stagedSeedDrifted, want: ExitDrift},
	{name: "seed resolve with no repair", command: "seed resolve", stage: stagedSeedDirty,
		want: ExitValidation},
	{name: "seed resolve recording a dirty seed rolled back", command: "seed resolve",
		args:  []string{"--rolled-back", "--reason", "removed the rows by hand"},
		stage: stagedSeedDirty, want: ExitOK},
	{name: "seed resolve over seeds with nothing between states", command: "seed resolve",
		args: []string{"--resume"}, stage: stagedSeeded, want: ExitOK},
	{name: "seed resolve over migrations still to run", command: "seed resolve",
		args: []string{"--resume"}, stage: seededProject, want: ExitRuntime},
	{name: "graph", command: "graph", stage: staged, want: ExitOK},
	{name: "the steps of a change across deploys", command: "graph", stage: stepping,
		declares: declaresSteps, want: ExitOK},
	{name: "the schema each migration builds", command: "graph", args: []string{"--schema"},
		stage: staged, want: ExitOK},
	{name: "the schema a Go project builds, as a diagram", command: "graph",
		args: []string{"--schema", "--format", "mermaid"}, stage: pendingGoProject, want: ExitOK,
		scripted: true},
	{name: "a diagram of a schema the migrations cannot say", command: "graph",
		args: []string{"--schema", "--format", "dot"}, stage: staged, want: ExitRuntime},
	{name: "a rendering migr graph does not know", command: "graph", args: []string{"--format", "svg"},
		stage: staged, want: ExitValidation},
	{name: "--json beside --format", command: "graph", args: []string{"--json", "--format", "dot"},
		stage: staged, want: ExitValidation},
	{name: "--to with no schema to stop", command: "graph", args: []string{"--to", versionAt(0)},
		stage: staged, want: ExitValidation},
	{name: "a version to stop the schema at that nothing carries", command: "graph",
		args: []string{"--schema", "--to", "20990101T000000"}, stage: staged, want: ExitValidation},
	{name: "dependencies that form a cycle", command: "graph", stage: stepping, declares: declaresCycle,
		want: ExitValidation},
	{name: "a migrations directory that is not there", command: "graph", stage: stagedNoDirectory,
		want: ExitRuntime},
	{name: "cutover with nothing waiting", command: "cutover", stage: stagedApplied, want: ExitOK},
	{name: "a cutover confirmed of a version nothing carries", command: "cutover",
		args: []string{"--confirm", "20990101T000000"}, stage: stagedApplied, want: ExitValidation},
	{name: "a cutover confirmed of a migration with no shadow table held", command: "cutover",
		args: []string{"--confirm", versionAt(0)}, stage: stagedApplied, want: ExitRuntime},
	{name: "a cutover over a database that will not answer", command: "cutover",
		stage: stagedUnreachable, want: ExitRuntime},
	{name: "retire with nothing kept", command: "retire", stage: stagedApplied, want: ExitOK},
	{name: "retire listing an original a cutover kept", command: "retire", stage: stagedRetired, want: ExitOK},
	{name: "a retirement of the original a cutover kept", command: "retire", args: []string{versionAt(0)},
		stage: stagedRetired, want: ExitOK},
	{name: "a retirement previewed", command: "retire", args: []string{versionAt(0), "--dry-run"},
		stage: stagedRetired, want: ExitOK},
	{name: "--dry-run with no version to preview", command: "retire", args: []string{"--dry-run"},
		stage: stagedApplied, want: ExitValidation},
	{name: "a retirement naming two versions", command: "retire", args: []string{versionAt(0), versionAt(1)},
		stage: stagedApplied, want: ExitValidation},
	{name: "a retirement of a version nothing carries", command: "retire", args: []string{"20990101T000000"},
		stage: stagedApplied, want: ExitValidation},
	{name: "a retirement of a migration that kept no original", command: "retire", args: []string{versionAt(0)},
		stage: stagedApplied, want: ExitRuntime},
	{name: "a retirement of a migration still waiting for its cutover", command: "retire",
		args: []string{versionAt(0)}, stage: stagedHeld, want: ExitRuntime},
	{name: "a retirement while another run holds the lock", command: "retire", args: []string{versionAt(0)},
		stage: stagedRetiredLocked, want: ExitLock},
	{name: "a retire over a database that will not answer", command: "retire", stage: stagedUnreachable,
		want: ExitRuntime},
}

// A row says whether a runtime answers for its migrations, because two rows turn on the answer:
// migr diff's desired schema is every migration folded forward, so its rows are Go projects a
// runtime has to answer for, while "a runtime that will not start" is about an adapter that exists
// and does not.

func TestEveryCommandEndsWithTheCodeSection5Documents(t *testing.T) {
	for _, c := range codes {
		t.Run(c.command+": "+c.name, func(t *testing.T) {
			dir, _, drivers := c.stage(t)

			_, _, err := runOptions(t, dir, &options{clock: ticking(noon), drivers: drivers,
				runtimes: registryFor(t, c.scripted, c.declares, c.act)},
				append(strings.Fields(c.command), c.args...)...)

			if got := ExitCode(err); got != c.want {
				t.Errorf("migr %s %v exited %d, want %d (%v)", c.command, c.args, got, c.want, err)
			}
		})
	}
}

// registryFor returns what answers for a row's migrations, which is the default where none does.
func registryFor(t *testing.T, scripted bool, declares, act string) *runtime.Registry {
	t.Helper()

	switch {
	case declares != "":
		return declaringRegistry(t, actEmits, declares)
	case !scripted:
		return runtimeRegistry(t, config.LanguageGo, config.LanguageTypeScript)
	case act != "":
		return scriptedRegistry(t, act)
	}

	return scriptedRegistry(t, actTypes)
}

func TestEveryCommandIsInTheExitCodeMatrix(t *testing.T) {
	covered := make(map[string]struct{}, len(codes))
	for _, c := range codes {
		covered[c.command] = struct{}{}
	}

	for _, path := range commandPaths(newRootCmd(), "") {
		if _, found := covered[path]; !found {
			t.Errorf("migr %s produces no documented exit code in this matrix", path)
			t.Log("An eleventh command is where a code stops meaning one thing across the CLI, so")
			t.Log("adding one costs saying which of the seven endings it can reach -- and a")
			t.Log("subcommand is a command, which a check reading only the top level would miss.")
		}
	}
}

// commandPaths names every command under one, subcommands included, as an operator types each.
func commandPaths(cmd *cobra.Command, prefix string) []string {
	var paths []string

	for _, sub := range cmd.Commands() {
		path := strings.TrimSpace(prefix + " " + sub.Name())
		paths = append(append(paths, path), commandPaths(sub, path)...)
	}

	return paths
}

func TestAReportOverABrokenDatabaseStillSucceeds(t *testing.T) {
	dir, _, drivers := everyState(t)

	for _, command := range []string{"status", "history"} {
		if _, _, err := runWith(t, dir, noon, drivers, command); err != nil {
			t.Errorf("migr %s over a drifted and dirty database failed: %v", command, err)
		}
	}

	_, _, err := runWith(t, dir, noon, drivers, "up")
	if got := ExitCode(err); got != ExitDrift {
		t.Errorf("migr up over that same database exited %d, want %d", got, ExitDrift)
		t.Log("The five states are a report's output rather than its failure, and migr up is the")
		t.Log("gate. Two commands answering different questions is not an inconsistency between")
		t.Log("them.")
	}
}

func TestAReportNeverReachesTheCodeForTheMigrationLock(t *testing.T) {
	for _, command := range []string{"status", "history", "validate"} {
		dir, f, drivers := project(t, twoTables()...)
		f.lockErr = driver.ErrLockTimeout

		if _, _, err := runWith(t, dir, noon, drivers, command); err != nil {
			t.Errorf("migr %s failed against a database whose lock is held: %v", command, err)
		}

		if f.asked("lock") {
			t.Errorf("migr %s took the migration lock, which no report may", command)
		}
	}
}

func TestABareInvocationPrintsHelpAndSucceeds(t *testing.T) {
	dir, _, drivers := staged(t)

	stdout, _, err := runWith(t, dir, noon, drivers)
	if err != nil {
		t.Fatalf("migr with no arguments: %v", err)
	}

	if !strings.Contains(stdout, "Available Commands") {
		t.Errorf("migr with no arguments printed no help:\n%s", stdout)
		t.Log("The root carries an Args check so that `migr nonsense` is refused rather than")
		t.Log("answered with help, and cobra runs no Args check on a command with nothing to run.")
	}
}

func TestAFailureIsWrittenToStderrAndNothingElse(t *testing.T) {
	dir, _, drivers := stagedOneWay(t)

	stdout, stderr, err := runWith(t, dir, noon, drivers, "down")
	if err == nil {
		t.Fatal("down succeeded over a migration nothing can undo")
	}

	if !strings.Contains(stderr, "migr: ") {
		t.Errorf("the failure did not reach stderr:\n%s", stderr)
	}

	if strings.Contains(stdout, "migr: ") {
		t.Errorf("the failure reached stdout, where a result belongs:\n%s", stdout)
	}
}

func TestAFailureIsOneJSONObjectOnStderrWhenJSONWasAskedFor(t *testing.T) {
	dir, _, drivers := stagedOneWay(t)

	_, stderr, err := runWith(t, dir, noon, drivers, "--json", "down")
	if err == nil {
		t.Fatal("down succeeded over a migration nothing can undo")
	}

	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	if len(lines) != 1 {
		t.Fatalf("--json wrote %d lines to stderr, want one object:\n%s", len(lines), stderr)
	}

	got := decodeFailure(t, lines[0])

	if got.Code != ExitRuntime || got.Migration != fileAt(0, "one_way") {
		t.Errorf("the failure reads %+v, want the code and the migration it happened in", got)
	}
}

func TestARunThatCommittedSomethingLeavesOneDocumentOnEachStream(t *testing.T) {
	dir, f, drivers := project(t, twoTables()...)
	f.refuse = "CREATE TABLE teams (id bigint);"

	stdout, stderr, err := runWith(t, dir, noon, drivers, "--json", "up")
	if err == nil {
		t.Fatal("up reported success for a refused statement")
	}

	var summary map[string]any
	if decErr := json.Unmarshal([]byte(stdout), &summary); decErr != nil {
		t.Errorf("stdout is not one document: %v\n%s", decErr, stdout)
		t.Log("A run that committed the first migration and failed on the second owes both")
		t.Log("answers, and putting the failure beside the summary would make stdout two")
		t.Log("documents, which nothing can parse.")
	}

	got := decodeFailure(t, strings.TrimSpace(stderr))

	if got.Migration != fileAt(1, "add_teams") || got.Operation != ir.KindRaw {
		t.Errorf("the failure reads %+v, want the migration and operation it happened in", got)
	}

	if got.Statement != 1 {
		t.Errorf("the failure sits at statement %d, want the one that was refused", got.Statement)
	}
}

func TestAnEditedMigrationIsReportedAsFieldsRatherThanAsAParagraph(t *testing.T) {
	moved := &engine.DriftError{
		Migration: migrationAt(0, "add_users"),
		Version:   versionAt(0),
		Direction: ir.Up,
		Recorded:  checksum.Checksum{Source: checksum.OfSource([]byte("as applied"))},
		Source:    checksum.OfSource([]byte("as edited")),
		AppliedAt: noon,
		Batch:     3,
		Ordinal:   1,
	}

	got := failureOf(moved)

	if strings.Contains(got.Error, "\n") {
		t.Errorf("the error field is a paragraph:\n%s", got.Error)
		t.Log("A DriftError renders four paragraphs of remediation, which is right for a terminal")
		t.Log("and unreadable as a JSON string. --json carries the values it is built from.")
	}

	if got.Migration != fileAt(0, "add_users") {
		t.Errorf("the failure names migration %q, want the file that was edited", got.Migration)
		t.Log("A drift refusal is not wrapped in an engine.MigrationError -- it is raised while")
		t.Log("the queue is being classified, before anything has a migration to fail in -- so it")
		t.Log("is the only failure that has to name its own.")
	}

	if got.Drift == nil {
		t.Fatalf("the failure carries no drift document: %+v", got)
	}

	if got.Drift.RecordedSource == got.Drift.CurrentSource || got.Drift.RecordedSource == "" {
		t.Errorf("the drift document reads %+v, want the two digests it moved between", got.Drift)
	}

	if got.Drift.Batch != 3 || got.Drift.Ordinal != 1 || got.Code != ExitDrift {
		t.Errorf("the drift document reads %+v (code %d), want the run that recorded it",
			got.Drift, got.Code)
	}
}

func TestAHalfRunMigrationIsReportedAsFieldsRatherThanAsAParagraph(t *testing.T) {
	stopped := &engine.DirtyError{
		Migration:     migrationAt(0, "add_users"),
		Direction:     ir.Up,
		LastStatement: 2,
		Statements:    5,
		Batch:         1,
		Ordinal:       1,
		Err:           errRefused,
	}

	got := failureOf(stopped)

	if strings.Contains(got.Error, "\n") {
		t.Errorf("the error field is a paragraph:\n%s", got.Error)
	}

	if got.Dirty == nil {
		t.Fatalf("the failure carries no dirty document: %+v", got)
	}

	if got.Dirty.LastStatement != 2 || got.Dirty.Statements != 5 {
		t.Errorf("the dirty document reads %+v, want how far the run got", got.Dirty)
	}

	if got.Dirty.Cause != errRefused.Error() {
		t.Errorf("the dirty document gives %q as the cause, want what stopped the run",
			got.Dirty.Cause)
	}
}

func TestAFailureAboutNoMigrationNamesNone(t *testing.T) {
	got := failureOf(errBothSelectors)

	if got.Migration != "" || got.Operation != "" || got.Drift != nil || got.Dirty != nil {
		t.Errorf("a refusal about two flags reads %+v, want the message alone", got)
	}

	if got.Error != errBothSelectors.Error() || got.Code != ExitRuntime {
		t.Errorf("the failure reads %+v, want the error itself", got)
	}
}

// named is one way a command fails about a migration, which every message must say which.
var named = []struct {
	name  string
	stage func(t *testing.T) (string, *fake, *driver.Registry)
	args  []string
	file  string
}{
	{name: "a migration nothing can undo", stage: stagedOneWay, args: []string{"down"},
		file: fileAt(0, "one_way")},
	{name: "a migration declared irreversible", stage: stagedIrreversible, args: []string{"down"},
		file: fileAt(0, "drop_sessions")},
	{name: "a statement the server refused", stage: stagedRefused, args: []string{"up"},
		file: fileAt(0, "add_users")},
	{name: "an operation the driver will not compile", stage: stagedUnsupported,
		args: []string{"up"}, file: fileAt(0, "add_users")},
	{name: "a migration edited after it was applied", stage: stagedDrifted, args: []string{"up"},
		file: fileAt(0, "add_users")},
	{name: "a database left between states", stage: stagedDirty, args: []string{"up"},
		file: fileAt(0, "add_users")},
	{name: "a version the database carries and no file describes", stage: stagedMissing,
		args: []string{"down"}, file: versionAt(0)},
	{name: "a migration this format cannot read", stage: stagedUnparsable, args: []string{"up"},
		file: fileAt(0, "add_users")},
}

func TestEveryFailureNamesTheMigrationItHappenedIn(t *testing.T) {
	for _, c := range named {
		t.Run(c.name, func(t *testing.T) {
			dir, _, drivers := c.stage(t)

			_, _, err := runWith(t, dir, noon, drivers, c.args...)
			if err == nil {
				t.Fatalf("migr %v succeeded", c.args)
			}

			if !strings.Contains(err.Error(), c.file) {
				t.Errorf("the failure does not name %s: %v", c.file, err)
				t.Log("Invariant #9: every user-facing error names the migration ID and the")
				t.Log("offending operation. An operator holding a message that names neither has")
				t.Log("to guess which of their migrations to open.")
			}
		})
	}
}

func TestAFailureFromAnOperationNamesIt(t *testing.T) {
	dir, _, drivers := stagedUnsupported(t)

	_, _, err := runWith(t, dir, noon, drivers, "up")
	if err == nil {
		t.Fatal("up succeeded over an operation the driver refuses")
	}

	if got := failureOf(err); got.Operation != ir.KindRaw {
		t.Errorf("the failure names operation %q, want the one that was refused", got.Operation)
	}

	if !strings.Contains(err.Error(), ir.KindRaw.String()) {
		t.Errorf("the message does not name the operation either: %v", err)
	}
}

// decodeFailure reads the object --json promised on stderr, failing the test rather than the command.
func decodeFailure(t *testing.T, line string) failure {
	t.Helper()

	var got failure
	if err := json.Unmarshal([]byte(line), &got); err != nil {
		t.Fatalf("the failure line is not JSON: %v\n%s", err, line)
	}

	return got
}

// migrationAt returns the migration the nth staged file describes, for an error built by hand.
func migrationAt(n int, name string) migration.Migration {
	parsed, err := migration.Parse(fileAt(n, name))
	if err != nil {
		panic(err)
	}

	return parsed
}

// staged is the project most cases run against: two migrations, both reversible.
func staged(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	return project(t, twoTables()...)
}

// stagedTenants is a project whose only database is a template over two tenants, so naming nothing names the group.
func stagedTenants(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := project(t, twoTables()...)
	write(t, filepath.Join(dir, config.DefaultFilename), strings.Replace(projectConfig,
		"dsn: ${DATABASE_URL:-"+scaffoldDSN+"}", "dsn: "+scaffoldDSN+"_{tenant}\n    tenants: [acme, globex]", 1))

	return dir, f, drivers
}

// devDSN is the disposable database replays in these tests run into, which the fake answers like any other.
const devDSN = "postgres://localhost/migr_dev"

// stagedDev is a project whose database reads as empty, which is what a replay starts from.
func stagedDev(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := staged(t)
	f.live = &schema.Snapshot{}

	return dir, f, drivers
}

// stagedDevApplied is a database a replay must not touch: its schema reads empty, and its history has migrations applied.
func stagedDevApplied(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := stagedApplied(t)
	f.live = &schema.Snapshot{}

	return dir, f, drivers
}

// stagedDevContended is an empty database whose statement outlasts every retry migr.yaml allows.
func stagedDevContended(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := stagedContended(t)
	f.live = &schema.Snapshot{}

	return dir, f, drivers
}

// stagedDevRefused is that project with one statement of its migrations refused by the database.
func stagedDevRefused(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := stagedRefused(t)
	f.live = &schema.Snapshot{}

	return dir, f, drivers
}

// stagedTenantUnreachable is that project with one tenant's database answering nothing.
func stagedTenantUnreachable(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := stagedTenants(t)
	f.unreachable = "_globex"

	return dir, f, drivers
}

// stagedUnpermitted is a project that permits no destruction, which every hand-written config is.
func stagedUnpermitted(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	return refusing(t)
}

// stagedDeclined is a project whose server compiles one operation and declares it cannot perform it.
func stagedDeclined(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	return declining(t)
}

// stagedUnknownRule is a project naming a lint rule nothing ships, which must fail rather than pass.
func stagedUnknownRule(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := project(t, twoTables()...)
	write(t, filepath.Join(dir, config.DefaultFilename),
		strings.Replace(projectConfig, allowingRaw,
			allowingRaw+"\n  rules:\n    no-such-rule: off\n", 1))

	return dir, f, drivers
}

// stagedUndecodable is a project whose migr.yaml carries a value of the wrong shape for its key.
func stagedUndecodable(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := project(t, twoTables()...)
	write(t, filepath.Join(dir, config.DefaultFilename), projectConfig+"safety:\n  lock_timeout: soon\n")

	return dir, f, drivers
}

// stagedUnreachable is a project whose database answers nothing, which --connect must fail over.
func stagedUnreachable(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := project(t, twoTables()...)
	f.openErr = errors.New("connection refused")

	return dir, f, drivers
}

// stagedFresh is the project migr init writes: a config, a migrations directory, and no migrations.
func stagedFresh(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	return project(t)
}

// stagedEmpty is a directory with nothing in it, for the commands that create a project.
func stagedEmpty(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	f := &fake{}

	return t.TempDir(), f, f.registry(t)
}

// stagedApplied is a project whose migrations have all run, for the cases that undo them.
func stagedApplied(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := project(t, twoTables()...)

	if _, _, err := runWith(t, dir, noon, drivers, "up"); err != nil {
		t.Fatalf("staging an applied project: %v", err)
	}

	return dir, f, drivers
}

// stagedRetired is an applied project whose first migration cut over through a shadow table and kept its original.
func stagedRetired(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	return stagedShadowAt(t, history.StageCutOver)
}

// stagedHeld is an applied project whose first migration is still held in sync, waiting for its cutover.
func stagedHeld(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	return stagedShadowAt(t, history.StageSyncing)
}

// stagedRetiredLocked is a project with an original to retire whose database will not hand over the lock.
func stagedRetiredLocked(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := stagedRetired(t)
	f.lockErr = driver.ErrLockTimeout

	return dir, f, drivers
}

// stagedShadowAt is an applied project whose first migration ran through a shadow table that stands at a stage.
func stagedShadowAt(t *testing.T, stage history.Stage) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := stagedApplied(t)
	f.shadows = true
	f.states = map[string]history.ShadowState{versionAt(0): {Version: versionAt(0), Table: "users",
		Shadow: usersShadow, Retired: usersRetired, Capture: usersCapture, Stage: stage, UpdatedAt: noon}}
	f.sizes = map[string]int64{usersRetired: 10 << 20}

	return dir, f, drivers
}

// stagedLocked is a project whose database will not hand over the migration lock.
func stagedLocked(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := project(t, twoTables()...)
	f.lockErr = driver.ErrLockTimeout

	return dir, f, drivers
}

// stagedDrifted is a project whose first migration was edited after it was applied.
func stagedDrifted(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := project(t, twoTables()...)

	if _, _, err := runWith(t, dir, noon, drivers, "up", "--step", "1"); err != nil {
		t.Fatalf("staging an applied migration to edit: %v", err)
	}

	write(t, filepath.Join(dir, scaffoldDir, fileAt(0, "add_users")),
		twoTables()[0].body()+"\n-- edited after it was applied\n")

	return dir, f, drivers
}

// stagedDirty is a project whose database carries a run that stopped between states.
func stagedDirty(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := project(t, twoTables()...)

	f.record(t, history.Record{
		Batch:         1,
		Ordinal:       1,
		Version:       versionAt(0),
		Name:          "add_users",
		Direction:     ir.Up,
		Outcome:       history.Dirty,
		Checksum:      checksum.Checksum{Source: checksum.OfSource(nil), IR: checksum.OfSource(nil)},
		Duration:      tick,
		LastStatement: 1,
		Error:         errRefused.Error(),
	})

	return dir, f, drivers
}

// stagedMissing is a project whose database carries a run for a file nobody kept.
func stagedMissing(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := stagedApplied(t)
	remove(t, dir, fileAt(0, "add_users"))

	return dir, f, drivers
}

// stagedIrreversible is a project whose one migration says in the file that it cannot be undone.
func stagedIrreversible(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := project(t,
		declaring("drop_sessions", "DROP TABLE legacy_sessions;", "the rows are gone"))

	if _, _, err := runWith(t, dir, noon, drivers, "up"); err != nil {
		t.Fatalf("staging a declared migration: %v", err)
	}

	return dir, f, drivers
}

// stagedOneWay is a project whose one migration authors no undo and declares none either.
func stagedOneWay(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := project(t, stagedMigration{name: "one_way", up: "DROP TABLE legacy;"})

	if _, _, err := runWith(t, dir, noon, drivers, "up"); err != nil {
		t.Fatalf("staging a one-way migration: %v", err)
	}

	return dir, f, drivers
}

// stagedRefused is a project whose first statement the database rejects.
func stagedRefused(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := project(t, twoTables()...)
	f.refuse = "CREATE TABLE users (id bigint);"

	return dir, f, drivers
}

// stagedUnsupported is a project holding an operation this driver will not compile at all.
func stagedUnsupported(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := project(t, twoTables()...)
	f.unsupported = "CREATE TABLE users (id bigint);"

	return dir, f, drivers
}

// stagedUnparsable is a project holding a file this format cannot tell the halves of.
func stagedUnparsable(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := project(t, twoTables()...)
	write(t, filepath.Join(dir, scaffoldDir, fileAt(0, "add_users")), "CREATE TABLE t (id bigint);\n")

	return dir, f, drivers
}

// stagedReadme is a project whose migrations directory holds a README, which discovery refuses.
func stagedReadme(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := project(t, twoTables()...)
	write(t, filepath.Join(dir, scaffoldDir, "README.md"), "# migrations\n")

	return dir, f, drivers
}

// stagedUnnamed is a project holding a file the migration grammar refuses to name.
func stagedUnnamed(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := project(t, twoTables()...)
	write(t, filepath.Join(dir, scaffoldDir, "not-a-migration.sql"), "-- migr:up\nSELECT 1;\n")

	return dir, f, drivers
}

// stagedNoDirectory is a project whose migrations directory the config names and nothing holds.
func stagedNoDirectory(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := project(t, twoTables()...)

	if err := os.RemoveAll(filepath.Join(dir, scaffoldDir)); err != nil {
		t.Fatalf("removing the migrations directory: %v", err)
	}

	return dir, f, drivers
}

// stagedUnreadable is a project holding a migration discovery names and nothing can open.
func stagedUnreadable(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := project(t, twoTables()...)

	link := filepath.Join(dir, scaffoldDir, fileAt(2, "add_repos"))
	if err := os.Symlink(filepath.Join(dir, scaffoldDir, "gone.sql"), link); err != nil {
		t.Fatalf("staging an unreadable migration: %v", err)
	}

	return dir, f, drivers
}

// stagedGo is a project whose language migr runs, over an adapter that will not start a process.
func stagedGo(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	return goProject(t, "add_users", "add_teams")
}

// stagedUnroutable is a project holding a migration written in a language nothing here reads.
func stagedUnroutable(t *testing.T) (string, *fake, *driver.Registry) {
	t.Helper()

	dir, f, drivers := staged(t)
	write(t, filepath.Join(dir, scaffoldDir, versionAt(2)+"_add_other.rb"), "puts 'not a migr runtime'\n")

	return dir, f, drivers
}

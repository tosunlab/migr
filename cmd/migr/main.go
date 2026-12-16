// Command migr is the CLI entrypoint for the migr migration framework.
//
// This is also the only place where database drivers and language runtimes are
// wired into the binary: each exports a constructor, and this package registers
// it by name and handles the error. Registration is explicit rather than an
// init() behind a blank import, because a duplicate name must be reportable and
// an init() has nowhere to report it. Core packages must never import
// a concrete driver or runtime directly (CLAUDE.md invariant #1), and depguard
// enforces that.
//
// main delegates to run so that deferred cleanup still executes: os.Exit does
// not unwind the stack, so any defer registered above it would be skipped.
//
// The one print left here is for the one failure that precedes the CLI. A
// registry that will not build happens before a flag is parsed, so nothing yet
// knows whether --json was asked for; everything after it is reported by
// internal/cli, which is the only place that does.
//
// # Why this handles signals
//
// A language runtime is spawned into a process group of its own, so the
// terminal's Ctrl-C reaches migr and not the child (M6-T5).
// Canceling the run is what sends $/cancel, waits the grace, and then kills
// that group; without it, an interrupted migr up would leave a runtime holding
// a database connection through callbacks nothing will ever answer.
//
// The second interrupt ends the process at once, because an operator who asks
// twice is not asking for a grace period: a cleanup wedged in an unlock or a
// session close would otherwise leave nothing but SIGKILL. signal.NotifyContext
// keeps catching the signal until its stop is called, so interruptible uses
// signal.Notify itself: on the first signal it stops listening, which has Go
// restore the default disposition, and only then cancels the run. Whatever sees
// the run canceled can count on the next interrupt reaching the kernel.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/tosunlab/migr/internal/cli"
	"github.com/tosunlab/migr/internal/remedy"
)

// buildDefect is what to do about a registry this binary built wrong, which no flag or file can fix.
const buildDefect = "this binary was built wrong, and no flag or file fixes that: report it at " +
	"https://github.com/tosunlab/migr/issues with the release you installed, and install another meanwhile"

func main() {
	os.Exit(run())
}

// run executes the CLI and returns the process exit code.
func run() int {
	engines, err := drivers()
	if err != nil {
		err = remedy.With(err, buildDefect)
		fmt.Fprint(os.Stderr, cli.Rendered(err))

		return cli.ExitCode(err)
	}

	languages, err := runtimes()
	if err != nil {
		err = remedy.With(err, buildDefect)
		fmt.Fprint(os.Stderr, cli.Rendered(err))

		return cli.ExitCode(err)
	}

	ctx, restore := interruptible(context.Background())
	defer restore()

	return cli.ExitCode(cli.Execute(ctx, engines, languages, os.Args[1:]))
}

// interruptible cancels the run on the first interrupt and leaves the second one to the kernel.
func interruptible(parent context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(parent)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)

	go func() {
		select {
		case <-signals:
		case <-ctx.Done():
		}

		signal.Stop(signals)
		cancel()
	}()

	return ctx, cancel
}

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/tosunlab/migr/internal/config"
	"github.com/tosunlab/migr/internal/remedy"
)

// defaultParallel is how many targets of a group run at once when --parallel says nothing.
const defaultParallel = 4

// errParallel marks a --parallel no fan-out could run with.
var errParallel = errors.New("--parallel is how many databases run at once, and must be at least 1")

// errTargetsFailed marks a fan-out in which at least one database failed, every other one having run to its own end.
var errTargetsFailed = errors.New("databases failed")

// grouped says, for each command a group of databases may name, whether one invocation fans out; any other command acts on one database.
var grouped = map[string]func(cmd *cobra.Command) bool{
	"migr up":           always,
	"migr down":         always,
	"migr status":       always,
	"migr history":      always,
	"migr plan":         always,
	"migr validate":     unlessReplaying,
	"migr graph":        always,
	"migr cutover":      always,
	"migr retire":       always,
	"migr seed":         always,
	"migr seed status":  always,
	"migr seed history": always,
	"migr seed down":    always,
	"migr diff":         whenChecking,
}

// always fans a command out over every group it is pointed at.
func always(*cobra.Command) bool { return true }

// whenChecking fans migr diff out only where it checks, since one that writes a migration writes one file for one database.
func whenChecking(cmd *cobra.Command) bool {
	check, err := cmd.Flags().GetBool("check")

	return err == nil && check
}

// fanOut wraps every command a group may name, so naming a group runs it once per database.
func fanOut(root *cobra.Command, opts *options) {
	var walk func(cmd *cobra.Command)

	walk = func(cmd *cobra.Command) {
		if fans, ok := grouped[cmd.CommandPath()]; ok && cmd.RunE != nil {
			cmd.RunE = fanned(opts, fans, cmd.RunE)
		}

		for _, sub := range cmd.Commands() {
			walk(sub)
		}
	}

	walk(root)
}

// fanned runs a command against one database as before, or once per database of the group --database names.
func fanned(opts *options, fans func(*cobra.Command) bool,
	run func(*cobra.Command, []string) error) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		if !fans(cmd) {
			return run(cmd, args)
		}

		targets := groupOf(opts)
		if len(targets) < 2 {
			return run(cmd, args)
		}

		if opts.parallel < 1 {
			return NewExitError(ExitValidation, remedy.With(fmt.Errorf("%w (got %d)", errParallel,
				opts.parallel), fmt.Sprintf("pass --parallel 1 or more; it defaults to %d", defaultParallel)))
		}

		return runGroup(cmd, opts, targets, args)
	}
}

// groupOf names the databases --database selects, which is nothing where the config does not load and one for a single database.
func groupOf(opts *options) []config.Named {
	cfg, err := config.Load(config.Resolve(opts.configPath))
	if err != nil {
		return nil
	}

	targets, err := cfg.Targets(opts.database)
	if err != nil {
		return nil
	}

	return targets
}

// outcome is how one database of a group ran: what it printed, and what it failed with.
type outcome struct {
	// name is the database, as --database names it.
	name string
	// stdout is everything it wrote to standard output.
	stdout bytes.Buffer
	// stderr is everything it wrote to standard error, its logs included.
	stderr bytes.Buffer
	// err is what failed it, nil where it succeeded.
	err error
}

// code is the exit code this database's own run returned.
func (o *outcome) code() int {
	return ExitCode(o.err)
}

// runGroup runs one command against every database of a group, at most --parallel at once, and reports each in order.
func runGroup(cmd *cobra.Command, opts *options, targets []config.Named, args []string) error {
	outcomes := make([]*outcome, len(targets))
	finished := make([]chan struct{}, len(targets))
	slots := make(chan struct{}, opts.parallel)
	invoked := invocationOf(cmd)

	var running sync.WaitGroup

	for i, target := range targets {
		outcomes[i] = &outcome{name: target.Name}
		finished[i] = make(chan struct{})

		running.Go(func() {
			defer close(finished[i])

			slots <- struct{}{}
			defer func() { <-slots }()

			outcomes[i].err = runOne(cmd.Context(), opts, pointedAt(invoked, args, target.Name),
				&outcomes[i].stdout, &outcomes[i].stderr)
		})
	}

	var reported error

	markdown := rendersMarkdown(cmd)

	for i, one := range outcomes {
		<-finished[i]

		if !opts.jsonOut {
			reported = errors.Join(reported, printOutcome(cmd.OutOrStdout(), cmd.ErrOrStderr(), one, markdown))
		} else if _, err := cmd.ErrOrStderr().Write(one.stderr.Bytes()); err != nil {
			reported = errors.Join(reported, fmt.Errorf("writing %s's log: %w", one.name, err))
		}
	}

	running.Wait()

	if opts.jsonOut {
		reported = errors.Join(reported, writeGroup(cmd.OutOrStdout(), outcomes))
	} else {
		reported = errors.Join(reported, printSummary(cmd.OutOrStdout(), outcomes, markdown))
	}

	return errors.Join(groupFailure(outcomes), reported)
}

// runOne runs one invocation as a command of its own, writing only to its own buffers.
func runOne(ctx context.Context, opts *options, args []string, stdout, stderr io.Writer) error {
	alone := &options{drivers: opts.drivers, runtimes: opts.runtimes, clock: opts.clock, observe: opts.observe,
		built: newBuiltDrivers(ctx)}
	root := rootCmd(alone)
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)

	err := root.ExecuteContext(ctx)

	return errors.Join(err, alone.built.close(context.WithoutCancel(ctx)))
}

// invocationOf is this command as it was invoked, every flag set but --database kept, read once since reading a flag set sorts it.
func invocationOf(cmd *cobra.Command) []string {
	invoked := strings.Fields(cmd.CommandPath())[1:]

	cmd.Flags().Visit(func(f *pflag.Flag) {
		if f.Name != "database" {
			invoked = append(invoked, "--"+f.Name+"="+f.Value.String())
		}
	})

	return invoked
}

// pointedAt is an invocation pointed at one database, its positional arguments after a "--".
func pointedAt(invoked, args []string, name string) []string {
	return slices.Concat(invoked, []string{"--database=" + name, "--"}, args)
}

// rendersMarkdown reports a command asked for Markdown, whose group then heads each database as Markdown does.
func rendersMarkdown(cmd *cobra.Command) bool {
	chosen := cmd.Flags().Lookup("format")

	return chosen != nil && rendering(chosen.Value.String()) == renderingMarkdown
}

// printOutcome writes one database's own output under a line naming it, its failure rendered after its log.
func printOutcome(stdout, stderr io.Writer, one *outcome, markdown bool) error {
	heading := "== " + one.name + "\n"
	if markdown {
		heading = "## " + code(one.name) + "\n\n"
	}

	if _, err := fmt.Fprintf(stdout, "%s%s", heading, one.stdout.Bytes()); err != nil {
		return fmt.Errorf("writing %s's output: %w", one.name, err)
	}

	if _, err := stderr.Write(one.stderr.Bytes()); err != nil {
		return fmt.Errorf("writing %s's log: %w", one.name, err)
	}

	if one.err == nil {
		return nil
	}

	if _, err := fmt.Fprint(stderr, Rendered(one.err)); err != nil {
		return fmt.Errorf("writing %s's failure: %w", one.name, err)
	}

	return nil
}

// printSummary writes one line per database of the group, after every one has reported.
func printSummary(w io.Writer, outcomes []*outcome, markdown bool) error {
	failed := failedOf(outcomes)

	var b strings.Builder

	if markdown {
		writeMarkdownSummary(&b, outcomes, len(failed))

		if _, err := io.WriteString(w, b.String()); err != nil {
			return fmt.Errorf("writing the summary: %w", err)
		}

		return nil
	}

	fmt.Fprintf(&b, "\n%d databases: %d succeeded, %d failed\n", len(outcomes), len(outcomes)-len(failed),
		len(failed))

	width := 0
	for _, one := range outcomes {
		width = max(width, len(one.name))
	}

	for _, one := range outcomes {
		status := "ok"
		if one.err != nil {
			status = fmt.Sprintf("failed (exit %d)", one.code())
		}

		fmt.Fprintf(&b, "  %-*s  %s\n", width, one.name, status)
	}

	if _, err := io.WriteString(w, b.String()); err != nil {
		return fmt.Errorf("writing the summary: %w", err)
	}

	return nil
}

// writeMarkdownSummary renders the group's summary as a table, for a pull-request comment.
func writeMarkdownSummary(b *strings.Builder, outcomes []*outcome, failed int) {
	fmt.Fprintf(b, "\n## %d databases: %d succeeded, %d failed\n\n| Database | Result |\n|---|---|\n",
		len(outcomes), len(outcomes)-failed, failed)

	for _, one := range outcomes {
		status := "ok"
		if one.err != nil {
			status = fmt.Sprintf("**failed** (exit %d)", one.code())
		}

		fmt.Fprintf(b, "| %s | %s |\n", code(one.name), status)
	}
}

// groupDoc is a whole fan-out as --json renders it: every database's result, in the order they were named.
type groupDoc struct {
	// Databases is every database's result.
	Databases []databaseDoc `json:"databases"`
	// Succeeded counts the databases whose run succeeded.
	Succeeded int `json:"succeeded"`
	// Failed counts the ones whose run failed.
	Failed int `json:"failed"`
}

// databaseDoc is one database's result: its exit code, what it printed, and what failed it.
type databaseDoc struct {
	// Database is its name, as --database names it.
	Database string `json:"database"`
	// Code is the exit code its own run returned.
	Code int `json:"code"`
	// Output is the document it wrote, an array where it wrote several, absent where it wrote none.
	Output json.RawMessage `json:"output,omitempty"`
	// Error is what failed it, absent where it succeeded.
	Error *failure `json:"error,omitempty"`
}

// writeGroup renders the whole fan-out as the one document --json promises on standard output.
func writeGroup(w io.Writer, outcomes []*outcome) error {
	doc := groupDoc{Databases: make([]databaseDoc, 0, len(outcomes))}

	for _, one := range outcomes {
		result := databaseDoc{Database: one.name, Code: one.code(), Output: documentsOf(one.stdout.Bytes())}

		if one.err != nil {
			reported := failureOf(one.err)
			result.Error = &reported
			doc.Failed++
		} else {
			doc.Succeeded++
		}

		doc.Databases = append(doc.Databases, result)
	}

	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")

	if err := encoder.Encode(doc); err != nil {
		return fmt.Errorf("writing the result: %w", err)
	}

	return nil
}

// documentsOf reads what one database printed under --json: its one document, an array of several, or nothing.
func documentsOf(printed []byte) json.RawMessage {
	decoder := json.NewDecoder(bytes.NewReader(printed))

	var documents []json.RawMessage

	for {
		var one json.RawMessage
		if err := decoder.Decode(&one); err != nil {
			break
		}

		documents = append(documents, one)
	}

	switch len(documents) {
	case 0:
		return nil
	case 1:
		return documents[0]
	}

	joined, err := json.Marshal(documents)
	if err != nil {
		return nil
	}

	return joined
}

// failedOf returns every database whose run failed, in the order the group named them.
func failedOf(outcomes []*outcome) []*outcome {
	var failed []*outcome

	for _, one := range outcomes {
		if one.err != nil {
			failed = append(failed, one)
		}
	}

	return failed
}

// groupFailure is what a fan-out exits with: nothing where every database succeeded, their shared code where every failure agrees, else a runtime failure.
func groupFailure(outcomes []*outcome) error {
	failed := failedOf(outcomes)
	if len(failed) == 0 {
		return nil
	}

	code := failed[0].code()
	named := make([]string, 0, len(failed))

	for _, one := range failed {
		if one.code() != code {
			code = ExitRuntime
		}

		named = append(named, fmt.Sprintf("%s (exit %d)", one.name, one.code()))
	}

	return NewExitError(code, remedy.With(fmt.Errorf("%d of %d %w: %s", len(failed), len(outcomes),
		errTargetsFailed, strings.Join(named, ", ")), "each one's own output above says why, and every "+
		"other database ran to its end; once it is fixed, run it again alone with --database "+failed[0].name))
}

package cli

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/tosunlab/migr/internal/capability"
	"github.com/tosunlab/migr/internal/remedy"
)

// rendering is how migr plan and migr validate write what they found for a reader rather than a program.
type rendering string

// The two renderings: the terminal's, and Markdown for a pull-request comment.
const (
	// renderingText is the terminal's rendering.
	renderingText rendering = "text"
	// renderingMarkdown is GitHub-flavored Markdown, which a pull-request comment renders.
	renderingMarkdown rendering = "markdown"
)

// renderings lists every rendering, in the order a refusal names them.
var renderings = []rendering{renderingText, renderingMarkdown}

// registerFormat binds --format on the two commands a pull request is reviewed with.
func registerFormat(cmd *cobra.Command, chosen *string) {
	cmd.Flags().StringVar(chosen, "format", string(renderingText),
		"text, or markdown for a pull-request comment")
}

// checkFormat refuses a rendering nothing writes, or one beside --json, before the command reaches anything.
func checkFormat(cmd *cobra.Command, opts *options, chosen string) error {
	if opts.jsonOut && cmd.Flags().Changed("format") {
		return NewExitError(ExitValidation, remedy.With(errBothRenderings, "pass --json or --format, not both"))
	}

	if !slices.Contains(renderings, rendering(chosen)) {
		return NewExitError(ExitValidation, remedy.With(fmt.Errorf("--format %q is not a rendering migr %s "+
			"writes", chosen, cmd.Name()), "pass --format text or markdown"))
	}

	return nil
}

// markdowner is a result that renders itself as Markdown as well as text.
type markdowner interface {
	fmt.Stringer
	// Markdown renders the result for a pull-request comment.
	Markdown() string
}

// writeRendered writes a result as --json, --format markdown or the terminal asks for it.
func writeRendered(w io.Writer, opts *options, chosen string, result markdowner) error {
	if opts.jsonOut || rendering(chosen) != renderingMarkdown {
		return writeResult(w, opts, result)
	}

	if _, err := io.WriteString(w, result.Markdown()); err != nil {
		return fmt.Errorf("writing result: %w", err)
	}

	return nil
}

// cell renders text inside one table cell, where a pipe ends the cell and a line break ends the row.
func cell(text string) string {
	return strings.NewReplacer("|", `\|`, "\r\n", "<br>", "\n", "<br>").Replace(text)
}

// code renders text as inline code in a table cell, with a fence of backticks longer than any run inside it.
func code(text string) string {
	fence := strings.Repeat("`", longestRun(text, '`')+1)
	padding := ""

	if strings.HasPrefix(text, "`") || strings.HasSuffix(text, "`") {
		padding = " "
	}

	return cell(fence + padding + text + padding + fence)
}

// fenced renders a block of text as a fenced code block, its fence longer than any run of backticks inside.
func fenced(language, text string) string {
	fence := strings.Repeat("`", max(3, longestRun(text, '`')+1))

	return fmt.Sprintf("%s%s\n%s\n%s\n", fence, language, strings.TrimRight(text, "\n"), fence)
}

// longestRun is the longest run of one rune in text.
func longestRun(text string, r rune) int {
	longest, run := 0, 0

	for _, c := range text {
		if c != r {
			run = 0

			continue
		}

		run++
		longest = max(longest, run)
	}

	return longest
}

// folded renders a block a reader opens only when they want it, under a one-line summary.
func folded(summary, body string) string {
	return fmt.Sprintf("<details><summary>%s</summary>\n\n%s\n</details>\n", summary, strings.TrimRight(body, "\n"))
}

// Markdown renders the plan for a pull-request comment: a table per migration, its statements folded beneath it.
func (p compiledPlan) Markdown() string {
	var b strings.Builder

	fmt.Fprintf(&b, "### migr plan: %s, %s%s\n\n", code(p.Database), p.Direction, describeBatch(p.Batch))

	if !p.Recorded {
		fmt.Fprintf(&b, "This database has no migration history table yet; `migr %s` would create it.\n\n",
			p.Direction)
	}

	if len(p.Migrations) == 0 {
		fmt.Fprintf(&b, "Nothing to do%s.\n", describeSkipped(p.Skipped))
		p.writeMarkdownNotes(&b)

		return b.String()
	}

	fmt.Fprintf(&b, "**%s, %s, %s%s.** Nothing was executed and nothing was recorded.\n",
		describeMigrations(len(p.Migrations)), describeOperations(p.countOperations()), p.describeCompiled(),
		describeSkipped(p.Skipped))

	p.writeMarkdownVerdict(&b)

	for _, m := range p.Migrations {
		m.writeMarkdown(&b, p.shown())
	}

	p.writeMarkdownNotes(&b)

	return b.String()
}

// writeMarkdownVerdict says whether any operation costs more than safety.max_lock_impact, where the lock axis is shown.
func (p compiledPlan) writeMarkdownVerdict(b *strings.Builder) {
	if !p.safety {
		return
	}

	over := p.countOverCeiling()
	if over == 0 {
		fmt.Fprintf(b, "\nNo operation exceeds `safety.max_lock_impact` (%s).\n", code(string(p.Ceiling)))

		return
	}

	fmt.Fprintf(b, "\n> [!WARNING]\n> **%s `safety.max_lock_impact` (%s)**, so `migr plan --require-safe` exits 5 "+
		"on this plan.\n", describeExceeding(over), code(string(p.Ceiling)))
}

// writeMarkdownNotes folds what the terminal rendering says after its summary, and the database's leftovers, under one heading.
func (p compiledPlan) writeMarkdownNotes(b *strings.Builder) {
	var notes strings.Builder

	p.writeDirectNote(&notes)
	p.writeSplitNote(&notes)
	p.writeRewriteNote(&notes)
	p.writeChunkedNote(&notes)
	p.writeDeferredNote(&notes)
	p.writeUnsupportedNote(&notes)
	p.writeUnrestorableNote(&notes)
	p.writeRefusedNote(&notes)
	p.Held.write(&notes)
	writeUnreleased(&notes, p.Unreleased)
	writeInvalidIndexes(&notes, p.InvalidIndexes)
	writeOrphans(&notes, p.OrphanedSlots)

	if strings.TrimSpace(notes.String()) == "" {
		return
	}

	fmt.Fprintf(b, "\n%s", folded("Notes", fenced("text", strings.TrimLeft(notes.String(), "\n"))))
}

// writeMarkdown renders one migration as a heading, a table of its operations, and its statements folded.
func (m compiledMigration) writeMarkdown(b *strings.Builder, ceiling capability.LockImpact) {
	fmt.Fprintf(b, "\n#### %d. %s\n\n", m.Ordinal, code(m.File))

	if len(m.Operations) > 0 {
		writeOperationTable(b, m.Operations, ceiling)
	}

	if annotations := m.annotations(); annotations != "" {
		fmt.Fprintf(b, "\n%s", fenced("text", annotations))
	}

	if statements, count := m.statements(); count > 0 {
		fmt.Fprintf(b, "\n%s", folded(describeStatements(count), fenced("sql", statements)))
	}
}

// annotations is what the terminal rendering says about a migration beside its operations, without its indentation.
func (m compiledMigration) annotations() string {
	var b strings.Builder

	m.writeDirect(&b)
	m.writeShadow(&b)
	m.writeResume(&b)
	m.writeParts(&b)
	m.writeNothing(&b)
	m.writeUnrestorable(&b)

	return dedented(b.String())
}

// dedented removes the indentation every non-blank line of a block shares, keeping how each sits relative to the rest.
func dedented(block string) string {
	lines := strings.Split(strings.Trim(block, "\n"), "\n")
	shared := -1

	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}

		indent := len(line) - len(strings.TrimLeft(line, " "))
		if shared < 0 || indent < shared {
			shared = indent
		}
	}

	for i, line := range lines {
		lines[i] = line[min(max(shared, 0), len(line)):]
	}

	return strings.Join(lines, "\n")
}

// statements lists every statement the migration's operations compiled to, each operation's under a comment naming it.
func (m compiledMigration) statements() (string, int) {
	var (
		b     strings.Builder
		count int
	)

	for _, op := range m.Operations {
		if len(op.Statements) == 0 {
			continue
		}

		fmt.Fprintf(&b, "-- %d %s\n", op.Index, op.Kind)

		for i, stmt := range op.Statements {
			if slices.Contains(op.NoTransaction, i+1) {
				fmt.Fprintf(&b, "-- %s\n", noTransactionMarker)
			}

			fmt.Fprintf(&b, "%s\n", stmt)
			count++
		}
	}

	return b.String(), count
}

// writeOperationTable renders one row per operation, with a lock column where the plan shows the lock axis.
func writeOperationTable(b *strings.Builder, ops []operation, ceiling capability.LockImpact) {
	if ceiling == "" {
		b.WriteString("| # | Operation | Runs as | Notes |\n|--:|---|---|---|\n")
	} else {
		b.WriteString("| # | Operation | Runs as | Lock | Notes |\n|--:|---|---|---|---|\n")
	}

	for _, op := range ops {
		fmt.Fprintf(b, "| %d | %s | %s |", op.Index, code(string(op.Kind)), cell(describeVerdict(op)))

		if ceiling != "" {
			fmt.Fprintf(b, " %s |", op.markdownLock(ceiling))
		}

		fmt.Fprintf(b, " %s |\n", cell(strings.Join(op.notes(ceiling), "; ")))
	}
}

// markdownLock renders what an operation costs, in bold where it costs more than the ceiling allows.
func (o operation) markdownLock(ceiling capability.LockImpact) string {
	described := strings.TrimSpace(o.describeLock(ceiling))
	if described == "" {
		return ""
	}

	verdict, qualified, _ := strings.Cut(described, " ")
	rendered := code(verdict)

	if o.OverCeiling {
		rendered = "**" + rendered + "**"
	}

	if qualified != "" {
		rendered += " " + cell(qualified)
	}

	return rendered
}

// notes are what the terminal rendering prints beneath an operation, each in one phrase.
func (o operation) notes(ceiling capability.LockImpact) []string {
	var notes []string

	if ceiling != "" && o.OverCeiling {
		notes = append(notes, fmt.Sprintf("%s **over `safety.max_lock_impact` (%s)**", overCeilingMarker,
			code(string(ceiling))))
	}

	if destroys := strings.TrimSpace(o.describeDestroys()); destroys != "" {
		notes = append(notes, destroys)
	}

	if o.Reason != "" {
		notes = append(notes, "× "+o.Reason)
	}

	if o.Rewrite != nil {
		notes = append(notes, fmt.Sprintf("\u21b3 rewritten (`%s`): %s, %s", rewriteKey(o.Rewrite.Name),
			describeReshaped(len(o.Statements), o.Rewrite.Plain), o.Rewrite.Reason))
	}

	if o.Rows != "" {
		notes = append(notes, "rows: "+o.Rows)
	}

	if o.Whole != "" {
		notes = append(notes, o.Whole)
	}

	if o.Chunks != nil {
		notes = append(notes, "chunks: "+o.Chunks.describe())
	}

	if o.Chunks != nil && o.Chunks.Refusal != "" {
		notes = append(notes, "× "+o.Chunks.Refusal)
	}

	if o.Deferred {
		notes = append(notes, "\u2192 compiled against the database when it runs")
	}

	return notes
}

// Markdown renders a validation run for a pull-request comment: what it found, as tables, and what that adds up to.
func (v validation) Markdown() string {
	var b strings.Builder

	fmt.Fprintf(&b, "### migr validate: %s (%s), %s\n\n", code(v.Database), v.Driver, describeMigrations(v.Checked))

	if len(v.Problems) == 0 {
		fmt.Fprintf(&b, "**No problems found%s.** %s\n", v.describeWarned(), sentence(v.describeDatabase()))
	} else {
		fmt.Fprintf(&b, "> [!CAUTION]\n> **%s in %s%s.**\n\n%s\n", describeProblems(len(v.Problems)),
			describeMigrations(v.faulted()), v.describeWarned(), sentence(v.describeDatabase()))
		writeFaultTable(&b, "Problems", v.Problems)
	}

	writeFaultTable(&b, "Warnings", v.Warnings)
	v.writeMarkdownUnchecked(&b)

	if v.Replay != nil {
		fmt.Fprintf(&b, "\n%s\n\n", v.Replay.describe())
		v.Replay.writeStopped(&b, "- ")
	}

	if remedy := v.describeRemedy(); remedy != "" {
		fmt.Fprintf(&b, "\n%s\n", remedy)
	}

	var invalid strings.Builder

	writeInvalidIndexes(&invalid, v.InvalidIndexes)

	if invalid.Len() > 0 {
		fmt.Fprintf(&b, "\n%s", fenced("text", strings.TrimLeft(invalid.String(), "\n")))
	}

	return b.String()
}

// sentence capitalizes text the terminal rendering continues a sentence with, so it can start one.
func sentence(text string) string {
	if text == "" {
		return text
	}

	return strings.ToUpper(text[:1]) + text[1:]
}

// writeFaultTable renders one list of findings as a table under a heading, and nothing for an empty one.
func writeFaultTable(b *strings.Builder, heading string, faults []fault) {
	if len(faults) == 0 {
		return
	}

	fmt.Fprintf(b, "\n#### %s\n\n| Migration | Where | Check | Detail |\n|---|---|---|---|\n", heading)

	for _, f := range faults {
		check := string(f.Check)
		if f.Rule != "" {
			check = string(f.Rule)
		}

		fmt.Fprintf(b, "| %s | %s | %s | %s |\n", code(f.File),
			cell(strings.TrimSuffix(strings.TrimSpace(describeWhere(f)), ":")), code(check), cell(f.Detail))
	}
}

// writeMarkdownUnchecked renders every half nothing could judge, which is not one that passed.
func (v validation) writeMarkdownUnchecked(b *strings.Builder) {
	if len(v.Unchecked) == 0 {
		return
	}

	b.WriteString("\n#### Not checked\n\n| Migration | Half | Operation | Why |\n|---|---|---|---|\n")

	for _, u := range v.Unchecked {
		operation := ""
		if u.Operation > 0 {
			operation = fmt.Sprintf("%d %s", u.Operation, code(string(u.Kind)))
		}

		fmt.Fprintf(b, "| %s | %s | %s | %s |\n", code(u.File), u.Direction, operation, cell(u.Reason))
	}
}

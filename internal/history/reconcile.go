package history

import (
	"slices"

	"github.com/tosunlab/migr/internal/checksum"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/migration"
)

// File is one discovered migration together with what its source hashes to now.
type File struct {
	// migration is the file discovery found, whose Filename is what a message renders.
	migration migration.Migration
	// source is the digest of the bytes it currently holds, the half that decides drift.
	source checksum.Digest
	// replaces are the versions this file folded in, which makes it a squash; empty for every other migration.
	replaces []string
}

// NewFile pairs a discovered migration with the digest of the source bytes it currently holds.
func NewFile(m migration.Migration, source []byte) File {
	return File{migration: m, source: checksum.OfSource(source)}
}

// Replacing returns the file as a squash that folded in the versions given.
func (f File) Replacing(versions []string) File {
	f.replaces = slices.Clone(versions)

	return f
}

// found reports whether a file was discovered for this version at all.
func (f File) found() bool {
	return f.migration.Version != ""
}

// Status is what one version reconciled to, and everything that answer was derived from.
type Status struct {
	// Version is the migration's UTC timestamp, and the key the file and the runs were joined on.
	Version string
	// Migration is the file this version was found in, zero when no file carries the version.
	Migration migration.Migration
	// Source is what that file hashes to now, zero when no file carries the version.
	Source checksum.Digest
	// Recorded is the run that left the migration in this state, zero when none did.
	Recorded Record
	// State is what this version reconciled to, and it is exactly one of the seven.
	State State
	// Through are the folded-in versions whose runs account for a squash's state, empty where its own runs do.
	Through []string
}

// Report is what a whole migrations directory reconciled to against one database's history.
type Report struct {
	// statuses is one entry per version that resolved to a state, in the order they are reported.
	statuses []Status
	// present distinguishes a report over a real history table from one over a database with none.
	present bool
}

// Resolved returns every version's state, and whether this database has a history table at all.
func (r Report) Resolved() ([]Status, bool) {
	return slices.Clone(r.statuses), r.present
}

// Reconcile folds a history log against the migrations on disk, one state per version.
func Reconcile(files []File, log Log) Report {
	if !log.Present() {
		return Report{}
	}

	ordered := log.Runs()
	runs := group(ordered)
	unexplained := unfiled(ordered, files)

	return Report{
		statuses: awaited(append(described(files, runs, unexplained), undescribed(unexplained, files, runs)...),
			log),
		present: true,
	}
}

// awaited names a dirty forward run whose shadow table is held in sync for what it is: waiting for a cutover.
func awaited(statuses []Status, log Log) []Status {
	for i, st := range statuses {
		if st.State == StateDirty && st.Recorded.Direction == ir.Up && log.waiting(st.Version) {
			statuses[i].State = StateWaiting
		}
	}

	return statuses
}

// group collects each version's runs, and is the only map here, built to be looked up and never walked.
func group(ordered []Record) map[string][]Record {
	runs := make(map[string][]Record, len(ordered))
	for _, rec := range ordered {
		runs[rec.Version] = append(runs[rec.Version], rec)
	}

	return runs
}

// described resolves every discovered migration, keeping the order the caller gave them in.
func described(files []File, runs map[string][]Record, unexplained []string) []Status {
	statuses := make([]Status, 0, len(files))
	for _, file := range files {
		version := file.migration.Version
		if len(file.replaces) > 0 && len(runs[version]) == 0 {
			statuses = append(statuses, replacedStatus(file, runs, unexplained))

			continue
		}

		statuses = append(statuses, status(version, file, fold(runs[version])))
	}

	return statuses
}

// A squash that has never run itself is answered by the runs of what it folded in. Every one of its
// own members carried, and none stopped partway, is applied: the database ran exactly what the squash
// describes. None of them, and nothing older than it that no file explains, is pending: a fresh
// database. Anything between is partial, which nothing may run over -- the squash would create what
// the database already holds. An older outstanding row no file explains counts too, because a squash
// folds from the beginning: it is what an earlier squash's release left on a database that skipped
// that release.

// replacedStatus answers a squash that never ran by what the runs of the versions it accounts for add up to.
func replacedStatus(file File, runs map[string][]Record, unexplained []string) Status {
	version := file.migration.Version

	var (
		through []string
		anchor  Record
		stopped bool
	)

	for _, older := range accountedBy(file, unexplained) {
		folded := fold(runs[older])
		if !folded.outstanding() {
			continue
		}

		through = append(through, older)
		stopped = stopped || folded.dirty
		anchor = later(anchor, folded.anchor)
	}

	st := Status{Version: version, Migration: file.migration, Source: file.source, Recorded: anchor,
		State: StatePartial, Through: through}

	switch {
	case len(through) == 0:
		st.State, st.Through = StatePending, nil
	case !stopped && carriesAll(file.replaces, through):
		st.State, st.Through = StateApplied, slices.Clone(file.replaces)
	}

	return st
}

// accountedBy lists the versions a squash answers for: its own members, and every older one no file explains.
func accountedBy(file File, unexplained []string) []string {
	versions := slices.Clone(file.replaces)

	for _, version := range unexplained {
		if version < file.migration.Version && !slices.Contains(versions, version) {
			versions = append(versions, version)
		}
	}

	slices.Sort(versions)

	return versions
}

// carriesAll reports whether every member of a squash is among the outstanding versions.
func carriesAll(members, outstanding []string) bool {
	for _, member := range members {
		if !slices.Contains(outstanding, member) {
			return false
		}
	}

	return true
}

// later returns whichever of two runs was recorded last, by batch and then by position within it.
func later(a, b Record) Record {
	if b.Batch > a.Batch || (b.Batch == a.Batch && b.Ordinal > a.Ordinal) {
		return b
	}

	return a
}

// squashed reports whether a squash among the files accounts for a version no file describes.
func squashed(version string, files []File) bool {
	return slices.ContainsFunc(files, func(file File) bool {
		return len(file.replaces) > 0 && version < file.migration.Version
	})
}

// undescribed resolves the versions the database still carries and no file or squash describes.
func undescribed(unexplained []string, files []File, runs map[string][]Record) []Status {
	var statuses []Status

	for _, version := range unexplained {
		folded := fold(runs[version])
		if !folded.outstanding() || squashed(version, files) {
			continue
		}

		statuses = append(statuses, status(version, File{}, folded))
	}

	return statuses
}

// unfiled lists the recorded versions no file describes, walking the runs rather than iterating a map.
func unfiled(ordered []Record, files []File) []string {
	claimed := make(map[string]bool, len(files))
	for _, file := range files {
		claimed[file.migration.Version] = true
	}

	var versions []string

	for _, rec := range ordered {
		if claimed[rec.Version] {
			continue
		}

		claimed[rec.Version] = true

		versions = append(versions, rec.Version)
	}

	slices.Sort(versions)

	return versions
}

// status renders one version's answer from its file and from what its runs folded to.
func status(version string, file File, folded folded) Status {
	return Status{
		Version:   version,
		Migration: file.migration,
		Source:    file.source,
		Recorded:  folded.anchor,
		State:     stateOf(folded, file),
	}
}

// stateOf names what a fold and a file add up to, and it is exactly one of the five.
func stateOf(folded folded, file File) State {
	switch {
	case folded.dirty:
		return StateDirty
	case !folded.carried:
		return StatePending
	case !file.found():
		return StateMissing
	case file.source != folded.anchor.Checksum.Source:
		return StateDrifted
	default:
		return StateApplied
	}
}

// folded is what one version's runs add up to: whether the database carries it, and which run said so.
type folded struct {
	// carried reports whether these runs leave this migration's changes in the database.
	carried bool
	// dirty reports whether a run left the schema between states and nothing later resolved it.
	dirty bool
	// anchor is the run that put the migration in this state, zero when none did.
	anchor Record
}

// outstanding reports whether the database is left holding something only a file could explain.
func (f folded) outstanding() bool {
	return f.carried || f.dirty
}

// fold replays one version's runs, since what a run left behind depends on what the runs before it did.
func fold(runs []Record) folded {
	var f folded
	for _, rec := range runs {
		f = f.after(rec)
	}

	return f
}

// after returns what this fold becomes once one more run has happened.
func (f folded) after(rec Record) folded {
	switch rec.Direction {
	case ir.Up:
		return f.afterUp(rec)
	case ir.Down:
		return f.afterDown(rec)
	}

	return f
}

// afterUp applies a forward run, which either carries the migration, leaves it dirty, or changes nothing.
func (f folded) afterUp(rec Record) folded {
	switch rec.Outcome {
	case Applied, Resolved:
		return folded{carried: true, anchor: rec}
	case Dirty:
		return stoppedPartway(rec)
	case Failed:
		return f
	}

	return f
}

// afterDown applies a rollback, which either gives the changes back, leaves it dirty, or changes nothing.
func (f folded) afterDown(rec Record) folded {
	switch rec.Outcome {
	case Applied, Resolved:
		return folded{anchor: rec}
	case Dirty:
		return stoppedPartway(rec)
	case Failed:
		return f
	}

	return f
}

// stoppedPartway marks a run that left the schema between states, which no other answer survives.
func stoppedPartway(rec Record) folded {
	return folded{dirty: true, anchor: rec}
}

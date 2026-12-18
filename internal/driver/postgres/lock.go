package postgres

import (
	"github.com/tosunlab/migr/internal/capability"
	"github.com/tosunlab/migr/internal/ir"
)

// missingValueRelease is the release that stores a column default instead of rewriting the table.
const missingValueRelease = 11

// storageImpact is what deleting a table's or an index's files costs, which they do under the lock.
//
// The files are unlinked at commit and the lock is released after it, so the hold grows with the
// relation: measured on 16 and 17, DROP TABLE went from 2.5 ms at 224 kB to 22 ms at 471 MB, and DROP
// INDEX from 1.6 ms at 136 kB to 30 ms at 760 MB.
const storageImpact = capability.LongExclusive

// rawImpact is permanent rather than pending: the framework cannot know what a raw statement does.
const rawImpact = capability.LockUnknown

// sequenceWriteImpact is what ALTER SEQUENCE and DROP SEQUENCE cost: a lock on the sequence a nextval waits on, held for a metadata moment.
//
// Measured on 16 and 17: ALTER took ShareRowExclusiveLock on the sequence and DROP AccessExclusiveLock, each of which
// a concurrent nextval blocked on and resumed the instant the statement ended; neither touched any table.
const sequenceWriteImpact = capability.BriefExclusive

// createExtensionImpact is lock_free: a create's install script builds only the extension's own new objects, with no pre-existing user table to lock.
//
// Measured on 16 and 17: inside an open transaction, CREATE EXTENSION hstore held no lock on any
// user relation and a concurrent UPDATE on an unrelated table committed without waiting. A drop is
// different and declared long_exclusive (storageImpact): it must lock every dependent before it can
// remove the extension, so DROP EXTENSION RESTRICT queues AccessExclusiveLock on a user table that
// holds a column of the extension's type (and on any extension-owned relation a client reads),
// behind readers and ahead of writers, until it reports the dependency or the lock wait times out.
const createExtensionImpact = capability.LockFree

// commentImpact is lock_free: COMMENT ON takes ShareUpdateExclusiveLock, which conflicts with no
// reader (AccessShareLock) or writer (RowExclusiveLock), so clients doing DML never wait on it.
//
// Measured on 16 and 17: inside an open transaction, COMMENT ON TABLE and COMMENT ON COLUMN each took
// one ShareUpdateExclusiveLock on the table and nothing stronger, and a concurrent INSERT and SELECT
// on the same table both committed without blocking while the comment's transaction stayed open.
const commentImpact = capability.LockFree

// lockImpact reports what an operation costs a live database on the server that was detected.
func (f serverFacts) lockImpact(op ir.Operation) capability.LockImpact {
	switch o := op.(type) {
	case ir.CreateTable:
		return capability.LockFree
	case ir.CreateSequence:
		return capability.LockFree
	case ir.AlterSequence, ir.DropSequence:
		return sequenceWriteImpact
	case ir.CreateExtension:
		return createExtensionImpact
	case ir.DropExtension:
		return storageImpact
	case ir.SetComment:
		return commentImpact
	case ir.CreateView:
		return viewImpact(o)
	case ir.AddColumn:
		return f.addColumnImpact(o)
	case ir.AlterColumn:
		return alterColumnImpact(o)
	case ir.AddIndex, ir.AddUnique, ir.AddPrimaryKey, ir.AddForeignKey, ir.AddCheck:
		return capability.LongExclusive
	case ir.DropTable, ir.DropIndex, ir.DropUnique, ir.DropPrimaryKey:
		return storageImpact
	case ir.RenameTable, ir.DropColumn, ir.RenameColumn, ir.DropForeignKey, ir.DropCheck,
		ir.DropView:
		return capability.BriefExclusive
	case ir.Raw:
		return rawImpact
	case ir.DataCopy:
		return capability.LongExclusive
	case ir.DataBackfill, ir.DataTransform:
		return capability.TableRewrite
	default:
		return capability.LockUnknown
	}
}

// viewImpact reports a new view as free, and a replacement as locking the view it overwrites.
func viewImpact(op ir.CreateView) capability.LockImpact {
	if op.OrReplace {
		return capability.BriefExclusive
	}

	return capability.LockFree
}

// addColumnImpact reports whether this server can store the default instead of rewriting rows.
func (f serverFacts) addColumnImpact(op ir.AddColumn) capability.LockImpact {
	if op.Column.Generated != nil {
		return capability.TableRewrite
	}

	if op.Column.Default == nil {
		return capability.BriefExclusive
	}

	if f.rewritesForDefault(op.Column.Default) {
		return capability.TableRewrite
	}

	return capability.BriefExclusive
}

// rewritesForDefault reports whether every existing row has to be given a value of its own.
func (f serverFacts) rewritesForDefault(d *ir.Default) bool {
	if !f.version.AtLeast(missingValueRelease) {
		return true
	}

	return f.volatileDefault(d)
}

// volatileDefault reports a default that produces a different value per row, as the server says.
func (f serverFacts) volatileDefault(d *ir.Default) bool {
	if d.Function != ir.FuncUUID {
		return false
	}

	return f.uuidDefault.volatile
}

// alterColumnImpact reports the worst of the changes an alteration asks for, since it runs them all.
func alterColumnImpact(op ir.AlterColumn) capability.LockImpact {
	if op.Type != nil {
		return capability.TableRewrite
	}

	if op.Nullable != nil && !*op.Nullable {
		return capability.LongExclusive
	}

	return capability.BriefExclusive
}

// referencedImpact is what adding a foreign key costs the table it references: SHARE ROW EXCLUSIVE until commit, which the zero-downtime suite holds to under load.
const referencedImpact = capability.BriefExclusive

// referencing declares what an operation costs the table it references, for a run to charge where its own table is new.
func referencing(op ir.Operation, v capability.Verdict) capability.Verdict {
	if _, adds := op.(ir.AddForeignKey); adds {
		return v.Referencing(referencedImpact)
	}

	return v
}

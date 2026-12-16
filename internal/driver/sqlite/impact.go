package sqlite

import (
	"github.com/tosunlab/migr/internal/capability"
	"github.com/tosunlab/migr/internal/ir"
)

// rawImpact is permanent rather than pending: the framework cannot know what a raw statement does.
const rawImpact = capability.LockUnknown

// rebuildImpact is what the table rebuild costs, and is what M8-T4's Emulated verdicts carry.
const rebuildImpact = capability.TableRewrite

// lockImpact reports what an operation costs a live database, measured rather than assumed.
func lockImpact(op ir.Operation) capability.LockImpact {
	switch op.(type) {
	case ir.AddColumn:
		if storedGenerated(op) {
			return rebuildImpact
		}

		return capability.BriefExclusive
	case ir.CreateTable, ir.CreateView, ir.DropView,
		ir.RenameTable, ir.RenameColumn:
		return capability.BriefExclusive
	case ir.DropTable, ir.AddIndex, ir.DropIndex, ir.AddUnique, ir.DropUnique:
		return capability.LongExclusive
	case ir.DropColumn:
		return capability.TableRewrite
	case ir.AlterColumn, ir.AddForeignKey, ir.DropForeignKey, ir.AddCheck, ir.DropCheck,
		ir.AddPrimaryKey, ir.DropPrimaryKey:
		return rebuildImpact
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

// referencedImpact is what adding a foreign key costs the rest of the database: the rebuild of the table it is added to, which the zero-downtime suite holds to under load where that table is new.
const referencedImpact = capability.BriefExclusive

// referencing declares what an operation costs the table it references, for a run to charge where its own table is new.
func referencing(op ir.Operation, v capability.Verdict) capability.Verdict {
	if _, adds := op.(ir.AddForeignKey); adds {
		return v.Referencing(referencedImpact)
	}

	return v
}

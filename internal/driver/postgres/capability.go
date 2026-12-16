package postgres

import (
	"errors"
	"fmt"

	"github.com/tosunlab/migr/internal/capability"
	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/ir"
)

// facts renders what this server is, for a capability set that reports itself.
func (f serverFacts) facts() capability.Facts {
	return capability.Facts{
		Driver:           Name,
		Server:           f.version.String(),
		TransactionalDDL: transactionalDDL,
		Capture:          f.capture,
	}
}

// rules declares every operation against one detected server, so no verdict is version-blind.
func (f serverFacts) rules() map[ir.Kind]capability.Rule {
	declared := make(map[ir.Kind]capability.Rule, len(ir.Kinds()))
	for _, kind := range ir.Kinds() {
		declared[kind] = f.verdict
	}

	return declared
}

// verdict answers both axes for one operation, on the server this declaration was built against.
func (f serverFacts) verdict(op ir.Operation) capability.Verdict {
	_, err := compile(op)
	if err != nil && !errors.Is(err, driver.ErrNeedsSession) {
		return capability.Unsupported(describeRefusal(err))
	}

	if problem := f.checkServer(op); problem != "" {
		return capability.Unsupported(problem)
	}

	if errors.Is(err, driver.ErrNeedsSession) {
		return f.enumVerdict(op)
	}

	return referencing(op, capability.Native(f.lockImpact(op)))
}

// ownedEnumStrategy names how this driver carries an enum column: an enum type it creates and drops with the column.
const ownedEnumStrategy = "owned enum type"

// addValueImpact is what ALTER TYPE ADD VALUE costs: it locks the type for a metadata moment and rewrites no table.
//
// Measured on 16 and 17: appending a label to an enum used by a million-row table left every reader and writer
// unblocked, where the rebuild it falls back to rewrites the table, so this is the lowered cost an Assessor confirms.
const addValueImpact = capability.BriefExclusive

// enumVerdict declares the cost of an operation this driver carries through an owned enum type, per op.
func (f serverFacts) enumVerdict(op ir.Operation) capability.Verdict {
	if altered, ok := op.(ir.AlterColumn); ok {
		return enumAlterVerdict(altered)
	}

	return capability.Emulated(ownedEnumStrategy, f.lockImpact(op))
}

// enumAlterVerdict declares a rewrite for an enum change, lowered to the in-place cost where it only inserts labels.
func enumAlterVerdict(op ir.AlterColumn) capability.Verdict {
	rewrite := capability.Emulated(ownedEnumStrategy, capability.TableRewrite)

	old, oldEnum := enumLabels(alterFrom(op))
	next, toEnum := op.Type.Values()
	if oldEnum && toEnum && onlyInsertions(old, next) && (op.Default == nil || !defaultNamesInserted(op.Default, old, next)) {
		return rewrite.Unless(appendLoweredImpact(op),
			"the enum type is migr's own and no column but this one uses it")
	}

	return rewrite
}

// appendLoweredImpact is what an in-place label append costs: the ADD VALUE cost, or the table scan a NOT NULL added beside it takes.
func appendLoweredImpact(op ir.AlterColumn) capability.LockImpact {
	if op.Nullable != nil && !*op.Nullable {
		return capability.LongExclusive
	}

	return addValueImpact
}

// checkServer reports what this server cannot do, which the version-blind compiler cannot know.
func (f serverFacts) checkServer(op ir.Operation) string {
	switch o := op.(type) {
	case ir.CreateTable:
		return f.checkTableDefaults(o)
	case ir.AddColumn:
		return f.checkDefaultFunction(o.Column.Default)
	case ir.AlterColumn:
		return f.checkDefaultFunction(o.Default)
	default:
		return ""
	}
}

// checkTableDefaults reports the first column default a new table declares that this server lacks.
func (f serverFacts) checkTableDefaults(op ir.CreateTable) string {
	for _, column := range op.Columns {
		if problem := f.checkDefaultFunction(column.Default); problem != "" {
			return problem
		}
	}

	return ""
}

// checkDefaultFunction reports a default function this server has no implementation of.
func (f serverFacts) checkDefaultFunction(d *ir.Default) string {
	if d == nil || d.Function != ir.FuncUUID || f.uuidDefault.exists {
		return ""
	}

	return fmt.Sprintf("the %s default compiles to %s, which this server does not have: it moved "+
		"into core in PostgreSQL %d and this server reports %s. Install pgcrypto, or generate the "+
		"value in the application", ir.FuncUUID, uuidFunction, uuidInCoreRelease, f.version)
}

// describeRefusal renders a compiler failure as a reason, treating anything unexpected as one.
func describeRefusal(err error) string {
	var refusal *driver.UnsupportedError
	if errors.As(err, &refusal) {
		return refusal.Reason
	}

	return fmt.Sprintf("%s cannot compile this operation: %v", Name, err)
}

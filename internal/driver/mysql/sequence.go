package mysql

import (
	"context"
	"fmt"
	"math"
	"strconv"

	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

// sequenceStrategy names how this driver carries out a sequence operation, which migr plan displays.
const sequenceStrategy = "MariaDB sequence"

// mariaHighest is the largest value a MariaDB sequence counts to, which an absent ascending max spells.
const mariaHighest = 9223372036854775806

// mariaLowest is the smallest value a MariaDB sequence counts to, which an absent descending min spells.
const mariaLowest = -9223372036854775807

// sequenceReason sends a sequence to a session, which only MariaDB builds and only its syntax spells.
const sequenceReason = "a stand-alone sequence is MariaDB's and MySQL has none, so whether this " +
	"server builds one is the flavor read from the database, and MariaDB's own attribute defaults " +
	"differ from the neutral ones, so the definition is spelled explicitly against the session"

// mysqlNoSequencesReason refuses a sequence on MySQL, which has no stand-alone counter at all.
const mysqlNoSequencesReason = "MySQL has no stand-alone sequence: AUTO_INCREMENT counts one column " +
	"of one table and there is no CREATE SEQUENCE. MariaDB 11.4 has them and this server is MySQL. " +
	"Use an AUTO_INCREMENT column, or a one-row table whose value a migration advances"

// isSequence reports whether an operation is one of the three a stand-alone sequence is changed by.
func isSequence(op ir.Operation) bool {
	switch op.(type) {
	case ir.CreateSequence, ir.AlterSequence, ir.DropSequence:
		return true
	default:
		return false
	}
}

// checkMariaSequence reports a definition MariaDB cannot hold or cannot read back unchanged, or "" when it can.
func checkMariaSequence(op ir.Operation) string {
	switch o := op.(type) {
	case ir.CreateSequence:
		return mariaSequenceProblem(o.SequenceDef)
	case ir.AlterSequence:
		return mariaSequenceProblem(o.Set)
	default:
		return ""
	}
}

// mariaSequenceProblem reports why MariaDB would misremember or reject a definition, measured on 11.4.
func mariaSequenceProblem(def schema.SequenceDef) string {
	if problem := statedEngineExtreme(def); problem != "" {
		return problem
	}

	return unholdableByMaria(def)
}

// statedEngineExtreme reports a bound set to MariaDB's own extreme, which it reports as absent and so never reads back.
func statedEngineExtreme(def schema.SequenceDef) string {
	if def.Ascending() && def.Max != nil && *def.Max == mariaHighest {
		return fmt.Sprintf("the maximum is %d, MariaDB's own highest, which the server reports as no "+
			"maximum at all, so a stated bound of it never reads back the same: leave the maximum out "+
			"and the driver spells the engine's highest for an unbounded ascending sequence", mariaHighest)
	}

	if !def.Ascending() && def.Min != nil && *def.Min == mariaLowest {
		return fmt.Sprintf("the minimum is %d, MariaDB's own lowest, which the server reports as no "+
			"minimum at all, so a stated bound of it never reads back the same: leave the minimum out "+
			"and the driver spells the engine's lowest for an unbounded descending sequence", mariaLowest)
	}

	return ""
}

// unholdableByMaria reports a definition MariaDB rejects outright, measured on 11.4 by the values it spells.
func unholdableByMaria(def schema.SequenceDef) string {
	low, high, start := spelledMin(def), spelledMax(def), def.EffectiveStart()
	increment, cache := def.EffectiveIncrement(), def.EffectiveCache()

	if problem := unparsableExtreme(low, high, start, increment, cache); problem != "" {
		return problem
	}

	if high == math.MaxInt64 {
		return fmt.Sprintf("the maximum is %d, int64's own ceiling, which MariaDB refuses as out of "+
			"range for a sequence (error 4085): its highest storable value is %d", high, mariaHighest)
	}

	if problem := reservedSpanOverflow(increment, cache); problem != "" {
		return problem
	}

	return startOutsideBounds(low, high, start)
}

// unparsableExtreme reports an attribute at int64's own floor, which MariaDB cannot even parse (error 1064).
func unparsableExtreme(low, high, start, increment, cache int64) string {
	for _, attr := range []struct {
		name  string
		value int64
	}{{"minimum", low}, {"maximum", high}, {"start", start}, {"increment", increment}, {"cache", cache}} {
		if attr.value == math.MinInt64 {
			return fmt.Sprintf("the %s is %d, int64's own floor, which MariaDB cannot parse (error "+
				"1064): its lowest storable value is %d", attr.name, attr.value, mariaLowest)
		}
	}

	return ""
}

// reservedSpanOverflow reports a cache and increment whose reserved batch overflows int64, which MariaDB refuses (error 4085).
func reservedSpanOverflow(increment, cache int64) string {
	step := increment
	if step < 0 {
		step = -step
	}

	if step == 0 || cache < (math.MaxInt64-step)/step {
		return ""
	}

	return fmt.Sprintf("a cache of %d reserving an increment of %d at a time overflows int64's "+
		"ceiling, which MariaDB refuses (error 4085): keep the cache below (%d - |increment|) / "+
		"|increment|", cache, increment, int64(math.MaxInt64))
}

// startOutsideBounds reports a start the engine's own extremes no longer bracket once they fill absent bounds.
func startOutsideBounds(low, high, start int64) string {
	if high > low && start >= low && start <= high {
		return ""
	}

	return fmt.Sprintf("once MariaDB's own extremes fill the absent bounds the sequence spans [%d, "+
		"%d] and starts at %d, which the server will not hold: give bounds and a start that bracket "+
		"each other", low, high, start)
}

// compileSequence refuses a sequence whose name MySQL cannot carry and otherwise defers it to a session.
func compileSequence(op ir.Operation, sequence string) ([]driver.Statement, error) {
	if problem := checkIdentifier("sequence", sequence); problem != "" {
		return nil, refuse(op, problem)
	}

	return nil, driver.NeedsSession(Name, op.Kind(), sequenceReason)
}

// expandCreateSequence renders a sequence against this session, which only MariaDB spells.
func (c *mysqlConn) expandCreateSequence(op ir.CreateSequence) ([]driver.Statement, error) {
	if c.version.variant != MariaDB {
		return nil, refuse(op, mysqlNoSequencesReason)
	}

	return one("CREATE SEQUENCE " + quote(op.Sequence) + sequenceClauses(op.SequenceDef)), nil
}

// expandAlterSequence restates how a sequence counts, leaving the value it has reached where it is.
func (c *mysqlConn) expandAlterSequence(op ir.AlterSequence) ([]driver.Statement, error) {
	if c.version.variant != MariaDB {
		return nil, refuse(op, mysqlNoSequencesReason)
	}

	return one("ALTER SEQUENCE " + quote(op.Sequence) + sequenceClauses(op.Set)), nil
}

// compileDropSequence renders a sequence drop directly, naming only the sequence and spelling no definition a session resolves.
func compileDropSequence(op ir.DropSequence) ([]driver.Statement, error) {
	if problem := checkIdentifier("sequence", op.Sequence); problem != "" {
		return nil, refuse(op, problem)
	}

	return one("DROP SEQUENCE " + quote(op.Sequence)), nil
}

// sequenceClauses spells every attribute explicitly, since MariaDB's own defaults are not the neutral ones.
func sequenceClauses(def schema.SequenceDef) string {
	clauses := " START WITH " + strconv.FormatInt(def.EffectiveStart(), 10) +
		" INCREMENT BY " + strconv.FormatInt(def.EffectiveIncrement(), 10) +
		" MINVALUE " + sequenceMin(def) + " MAXVALUE " + sequenceMax(def) +
		" CACHE " + strconv.FormatInt(def.EffectiveCache(), 10)

	if def.Cycle {
		return clauses + " CYCLE"
	}

	return clauses + " NOCYCLE"
}

// sequenceMin spells the lowest value, the engine's own where a descending sequence states none.
func sequenceMin(def schema.SequenceDef) string {
	return strconv.FormatInt(spelledMin(def), 10)
}

// sequenceMax spells the highest value, the engine's own where an ascending sequence states none.
func sequenceMax(def schema.SequenceDef) string {
	return strconv.FormatInt(spelledMax(def), 10)
}

// spelledMin is the lowest value this driver writes, the engine's own where a descending sequence states none.
func spelledMin(def schema.SequenceDef) int64 {
	if low := def.EffectiveMin(); low != nil {
		return *low
	}

	return mariaLowest
}

// spelledMax is the highest value this driver writes, the engine's own where an ascending sequence states none.
func spelledMax(def schema.SequenceDef) int64 {
	if high := def.EffectiveMax(); high != nil {
		return *high
	}

	return mariaHighest
}

// sequenceColumns is what one read of a MariaDB sequence answers about how it counts.
const sequenceColumns = "minimum_value, maximum_value, start_value, increment, cache_size, cycle_option"

// readSequences reads every stand-alone sequence this database holds, which only MariaDB has.
func (c *mysqlConn) readSequences(ctx context.Context, tables []tableRow) ([]schema.Sequence, error) {
	var sequences []schema.Sequence

	for _, found := range tables {
		if found.kind != sequenceType {
			continue
		}

		sequence, err := c.readSequence(ctx, found.name)
		if err != nil {
			return nil, err
		}

		sequences = append(sequences, sequence)
	}

	return sequences, nil
}

// readSequence reads one sequence's attributes from the sequence itself, as MariaDB holds them in it.
func (c *mysqlConn) readSequence(ctx context.Context, name string) (schema.Sequence, error) {
	var low, high, start, increment, cache, cycle int64

	query := "SELECT " + sequenceColumns + " FROM " + quote(name)
	if err := c.runner().QueryRowContext(ctx, query).Scan(&low, &high, &start, &increment, &cache,
		&cycle); err != nil {
		return schema.Sequence{}, fmt.Errorf("%w: reading sequence %q of database %q: %w",
			ErrIntrospect, name, c.database, err)
	}

	return schema.Sequence{Name: name, SequenceDef: sequenceDefOf(low, high, start, increment, cache,
		cycle), Beyond: sequenceBeyond(increment, cache)}, nil
}

// sequenceDefOf builds a definition from what the sequence holds, folding the engine's extremes to absent.
func sequenceDefOf(low, high, start, increment, cache, cycle int64) schema.SequenceDef {
	def := schema.SequenceDef{Start: new(start), Min: new(low), Max: new(high), Cycle: cycle != 0}

	if increment != 0 {
		def.Increment = new(increment)
	}

	if def.Ascending() && high == mariaHighest {
		def.Max = nil
	}

	if !def.Ascending() && low == mariaLowest {
		def.Min = nil
	}

	if cache >= 1 {
		def.Cache = new(cache)
	} else {
		def.Cache = nil
	}

	return def
}

// sequenceBeyond marks a sequence this operation set cannot spell, which a NOCACHE or zero-increment one is.
func sequenceBeyond(increment, cache int64) *schema.Unrepresented {
	switch {
	case increment == 0:
		return &schema.Unrepresented{Detail: "this sequence increments by 0, which MariaDB draws " +
			"with auto_increment_increment at run time, and the operation set spells a fixed step only"}
	case cache < 1:
		return &schema.Unrepresented{Detail: "this sequence is NOCACHE, which reserves nothing, and " +
			"the operation set has no cache below one to spell it with"}
	default:
		return nil
	}
}

package migr

import (
	"context"
	"testing"

	"github.com/tosunlab/migr/sdk/go/internal/wire"
)

// stagedDeclarations swaps the declaration registry for one test, so registrations do not leak.
func stagedDeclarations(t *testing.T, declared ...Declaration) {
	t.Helper()

	previous := declarations
	t.Cleanup(func() { declarations = previous })

	declarations = &declareRegistry{}

	for _, declare := range declared {
		declarations.add(declare)
	}
}

func TestDeclareEmitsEveryDeclarationThroughTheHostAndReportsTheCount(t *testing.T) {
	stagedDeclarations(t,
		func(ctx context.Context, s *Schema) error {
			return s.Apply(ctx, Raw{Driver: "postgres", SQL: "CREATE TABLE users (id bigint)"})
		},
		func(ctx context.Context, s *Schema) error {
			return s.Apply(ctx, Raw{Driver: "postgres", SQL: "CREATE TABLE teams (id bigint)"})
		},
	)

	e := dial(t)
	e.greet()

	applied := 0
	id := e.send(wire.SchemaDeclare, struct{}{})

	answer := e.answer(id, func(m *wire.Message) *wire.Message {
		if m.Method == wire.HostSchemaApply {
			applied++
		}

		return recorded(t, m)
	})

	var emitted wire.DeclareResult

	decode(t, answer, &emitted)

	if applied != 2 || emitted.Operations != 2 {
		t.Errorf("declare made %d apply calls and reported %d operations, want 2 and 2",
			applied, emitted.Operations)
	}
}

func TestDeclareWithNoDeclarationsEmitsNothing(t *testing.T) {
	stagedDeclarations(t)

	e := dial(t)
	e.greet()

	id := e.send(wire.SchemaDeclare, struct{}{})

	var emitted wire.DeclareResult

	decode(t, e.answer(id, func(m *wire.Message) *wire.Message { return recorded(t, m) }), &emitted)

	if emitted.Operations != 0 {
		t.Errorf("an empty declaration set reported %d operations, want 0", emitted.Operations)
	}
}

func TestDeclareRunsDeclarationsInRegistrationOrder(t *testing.T) {
	var order []string

	stagedDeclarations(t,
		func(ctx context.Context, s *Schema) error { order = append(order, "first"); return nil },
		func(ctx context.Context, s *Schema) error { order = append(order, "second"); return nil },
	)

	e := dial(t)
	e.greet()

	id := e.send(wire.SchemaDeclare, struct{}{})
	e.answer(id, func(m *wire.Message) *wire.Message { return recorded(t, m) })

	if len(order) != 2 || order[0] != "first" || order[1] != "second" {
		t.Errorf("declarations ran in order %v, want [first second]", order)
	}
}

func TestADeclarationThatFailsIsReportedAsMigrationFailed(t *testing.T) {
	stagedDeclarations(t, func(ctx context.Context, s *Schema) error { return errMigration })

	e := dial(t)
	e.greet()

	id := e.send(wire.SchemaDeclare, struct{}{})

	if slug := slugOf(t, e.answer(id, nil)); slug != "migration_failed" {
		t.Errorf("a failed declaration is %q, want migration_failed", slug)
	}
}

package migr

import (
	"context"
	"sync"
)

// declareSubject is what a declared schema's recording is keyed by, since it names no migration.
const declareSubject = "schema"

// Declaration describes part of the desired schema, emitting through the Schema it is given.
type Declaration func(ctx context.Context, s *Schema) error

// declarations is every schema declaration this program registered, in registration order.
var declarations = &declareRegistry{}

// declareRegistry holds the declarations a program registered, in the order it registered them.
type declareRegistry struct {
	mu       sync.Mutex
	declared []Declaration
}

// DeclareSchema registers one declaration of the desired schema, run in registration order.
func DeclareSchema(declare Declaration) {
	declarations.add(declare)
}

// add records one declaration, ignoring a nil one so a stray registration emits nothing.
func (r *declareRegistry) add(declare Declaration) {
	if declare == nil {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.declared = append(r.declared, declare)
}

// all returns the declarations in registration order, as a copy nothing outside can mutate.
func (r *declareRegistry) all() []Declaration {
	r.mu.Lock()
	defer r.mu.Unlock()

	return append([]Declaration(nil), r.declared...)
}

// run emits every declaration's operations through one schema, in registration order.
func (r *declareRegistry) run(ctx context.Context, s *Schema) error {
	for _, declare := range r.all() {
		if err := declare(ctx, s); err != nil {
			return err
		}
	}

	return nil
}

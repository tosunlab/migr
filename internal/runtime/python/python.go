package python

import (
	"context"

	"github.com/tosunlab/migr/internal/runtime"
)

// Name is the language this adapter runs, spelled as migr.yaml spells migrations.language.
const Name = "python"

// module is the runtime the SDK installs, started with python -m so argv carries nothing it reads.
//
// The interpreter runs it under -B, which keeps it from writing __pycache__ into the migrations
// directory as it imports each migration -- a directory the engine's own flat, strict discovery
// (internal/migration) would then refuse. -B is consumed by the interpreter and never reaches the
// runtime's argv, so docs/protocol.md §9's no-argv rule holds, and the environment stays the
// engine's own as §9 requires rather than carrying a PYTHONDONTWRITEBYTECODE this adapter set.
const module = "migr"

// Adapter runs Python migrations through the migr package installed for the project's interpreter.
type Adapter struct{}

// compile-time proof that this adapter satisfies the contract a session starts its runtime through.
var _ runtime.Runtime = (*Adapter)(nil)

// New returns the Python runtime adapter, which reaches nothing until it is asked for a Command.
func New() (runtime.Runtime, error) {
	return &Adapter{}, nil
}

// Name reports the language this adapter runs.
func (a *Adapter) Name() string {
	return Name
}

// Discover reports whether this machine has any Python on PATH, opening no process to find out.
func (a *Adapter) Discover(_ context.Context) error {
	_, err := find()

	return err
}

// Command resolves the project's interpreter and confirms migr is importable from it.
func (a *Adapter) Command(ctx context.Context, p runtime.Project) (runtime.Command, error) {
	path, err := a.resolve(ctx, p)
	if err != nil {
		return runtime.Command{}, err
	}

	return runtime.Command{Path: path, Args: []string{"-B", "-m", module}, Dir: p.Root}, nil
}

// resolve asks the interpreter what it is and whether migr is there, reporting the version first.
func (a *Adapter) resolve(ctx context.Context, p runtime.Project) (string, error) {
	if err := p.Check(); err != nil {
		return "", err
	}

	found, err := ask(ctx, p.Root)
	if err != nil {
		return "", err
	}

	if err := found.supported(); err != nil {
		return "", err
	}

	if found.packageDir == "" {
		return "", notInstalled(found.path, p.Root)
	}

	return found.path, nil
}

package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"testing"

	"github.com/tosunlab/migr/internal/ir"
)

// declaredDir is where the declared-schema fixture and its per-language sources live.
const declaredDir = "testdata/declared"

// manifestFile is the neutral operations list both SDKs must emit for the declared schema.
const manifestFile = "manifest.json"

// DeclaredManifest returns the operations the declared-schema fixture states, and their canonical bytes.
func DeclaredManifest() (ir.Operations, []byte, error) {
	raw, err := tree.ReadFile(path.Join(declaredDir, manifestFile))
	if err != nil {
		return nil, nil, fmt.Errorf("reading the declared-schema manifest: %w", err)
	}

	var compacted json.RawMessage
	if err := json.Unmarshal(raw, &compacted); err != nil {
		return nil, nil, fmt.Errorf("the declared-schema manifest is not JSON: %w", err)
	}

	return canonical("operations", compacted)
}

// DeclaredSources returns one language's expression of the declared schema, a directory of declarations.
func DeclaredSources(language string) (fs.FS, error) {
	dir := path.Join(declaredDir, language)

	if _, err := fs.Stat(tree, dir); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrNoSources, language)
	}

	sub, err := fs.Sub(tree, dir)
	if err != nil {
		return nil, fmt.Errorf("opening the %s declared-schema sources: %w", language, err)
	}

	return sub, nil
}

// RunDeclared holds one language's declarations to the operations the fixture states, byte for byte.
func (s Suite) RunDeclared(t *testing.T) {
	t.Helper()

	for _, problem := range s.checkDeclared(t.Context()) {
		t.Error(problem)
	}
}

// checkDeclared starts a session over the schema directory, calls Declare, and holds it to the manifest.
func (s Suite) checkDeclared(ctx context.Context) []string {
	_, want, err := DeclaredManifest()
	if err != nil {
		return []string{"the declared-schema manifest could not be read: " + err.Error()}
	}

	if s.Runtime == nil {
		return []string{"the suite has no runtime, so there is nothing to hold to the declaration"}
	}

	session, _, err := s.open(ctx)
	if err != nil {
		return []string{fmt.Sprintf("%s: the runtime never started: %v", s.Runtime.Name(), err)}
	}

	defer func() { _ = session.Close(context.WithoutCancel(ctx)) }()

	ops, err := session.Declare(ctx)
	if err != nil {
		return []string{fmt.Sprintf("%s: declaring the schema failed: %v", s.Runtime.Name(), err)}
	}

	got, err := ir.Marshal(ops)
	if err != nil {
		return []string{fmt.Sprintf("%s: re-encoding the declared operations: %v",
			s.Runtime.Name(), err)}
	}

	if string(got) == string(want) {
		return nil
	}

	return []string{fmt.Sprintf("%s: the declared schema is not the one the fixture states\n got "+
		"%s\nwant %s", s.Runtime.Name(), got, want)}
}

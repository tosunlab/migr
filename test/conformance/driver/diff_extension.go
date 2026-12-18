package driver

import (
	"context"
	"testing"

	"github.com/tosunlab/migr/internal/diff"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

// An extension's name is the engine's, not the suite's, so a driver that installs extensions names
// what this suite may install: at least one at its default version and one at another. Allowing
// create_extension and naming none fails rather than skipping. The claims are that each reads back
// at the version it was installed at, a defaulted one with the version the server chose stated;
// that pinning exactly that version proposes nothing and installs and undoes as itself; that a drop
// comes back from the version it recorded; and that two stated versions are refused rather than
// reinstalled.

// checkExtensions installs the driver's sample extensions through the differ, drops them, and asks for a version change.
func (s Diff) checkExtensions(t *testing.T) {
	s.clear(context.WithoutCancel(t.Context()))
	s.clearSequences(context.WithoutCancel(t.Context()))
	s.clearExtensions(context.WithoutCancel(t.Context()))
	t.Cleanup(func() { s.clearExtensions(context.WithoutCancel(t.Context())) })

	probe := ir.CreateExtension{Extension: "migr_probe"}
	if !s.Conn.Capabilities().Resolve(probe).Allowed() {
		if _, err := s.Driver.Compile(probe); err == nil {
			t.Error("the verdict refuses an extension and the compiler installs one anyway")
		}

		if len(s.Extensions) > 0 {
			t.Error("the driver names extensions to install and refuses to install any")
		}

		return
	}

	defaulted, versioned := samples(s.Extensions)
	if defaulted == nil || versioned == nil {
		t.Fatal("create_extension is allowed and Extensions does not name one extension at its " +
			"default version and one at another, so nothing here can hold the driver to either")
	}

	built := schema.Snapshot{Extensions: s.Extensions}
	s.checkThereAndBack(t, "installing the extensions", schema.Snapshot{}, built)
	s.perform(t, "installing the extensions", s.proposed(t, "installing the extensions",
		schema.Snapshot{}, built, diff.Renames{}))

	chosen := s.chosenVersion(t, defaulted.Name)
	pinned := schema.Snapshot{Extensions: []schema.Extension{{Name: defaulted.Name,
		ExtensionDef: schema.ExtensionDef{Version: &chosen}}, *versioned}}
	if ops, refused := diff.Diff(s.read(t), pinned, diff.Renames{}); len(ops) != 0 || len(refused) != 0 {
		t.Errorf("pinning %s at the version the server chose (%q) proposed %v and refused %v",
			defaulted.Name, chosen, ops, refused)
	}

	s.checkThereAndBack(t, "dropping the extensions", built, schema.Snapshot{})
	s.clearExtensions(context.WithoutCancel(t.Context()))
	s.checkThereAndBack(t, "installing at the default version stated", schema.Snapshot{}, pinned)

	s.perform(t, "installing the extensions again", s.proposed(t, "installing the extensions again",
		schema.Snapshot{}, built, diff.Renames{}))

	moved := schema.Snapshot{Extensions: []schema.Extension{*defaulted,
		{Name: versioned.Name, ExtensionDef: schema.ExtensionDef{Version: new("0-not-installed")}}}}
	if ops, refused := diff.Diff(s.read(t), moved, diff.Renames{}); len(ops) != 0 || len(refused) != 1 {
		t.Errorf("moving %s to another stated version proposed %v and refused %v, want one refusal "+
			"and nothing proposed", versioned.Name, ops, refused)
	}
}

// chosenVersion reads the version the server installed an extension at, which a driver states even where nobody asked for one.
func (s Diff) chosenVersion(t *testing.T, name string) string {
	t.Helper()

	read, held := s.read(t).Extension(name)
	if !held {
		t.Fatalf("the engine does not read back the extension %s it just installed", name)
	}

	if read.Version == nil {
		t.Fatalf("the engine reads %s back with no version; a snapshot states the installed version, "+
			"or a migration pinning the version it was installed at could never agree with it", name)
	}

	return *read.Version
}

// samples returns the first extension at its default version and the first at another, either nil where there is none.
func samples(extensions []schema.Extension) (defaulted, versioned *schema.Extension) {
	for i := range extensions {
		switch {
		case extensions[i].Version == nil && defaulted == nil:
			defaulted = &extensions[i]
		case extensions[i].Version != nil && versioned == nil:
			versioned = &extensions[i]
		}
	}

	return defaulted, versioned
}

// clearExtensions drops every extension the driver named, which another run may have left installed.
func (s Diff) clearExtensions(ctx context.Context) {
	for _, extension := range s.Extensions {
		stmts, err := s.Driver.Compile(ir.DropExtension{Extension: extension.Name})
		if err != nil {
			continue
		}

		for _, stmt := range stmts {
			_ = s.Conn.Exec(ctx, stmt)
		}
	}
}

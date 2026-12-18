package migr

import (
	"context"
	"testing"
)

func TestAnExtensionInstallsAtTheServerDefaultWhenNoVersionIsStated(t *testing.T) {
	document, err := documentOf(CreateExtension{Extension: "pgcrypto"})
	if err != nil {
		t.Fatalf("an extension at the server's default is refused: %v", err)
	}

	want := `{"op":"create_extension","extension":"pgcrypto"}`
	if string(document) != want {
		t.Errorf("a default-version extension does not omit its version\n got %s\nwant %s",
			document, want)
	}
}

func TestAnExtensionStatesTheVersionItIsInstalledAt(t *testing.T) {
	document, err := documentOf(CreateExtension{Extension: "hstore",
		ExtensionDef: ExtensionDef{Version: Release("1.4")}})
	if err != nil {
		t.Fatalf("an extension at a stated version is refused: %v", err)
	}

	want := `{"op":"create_extension","extension":"hstore","version":"1.4"}`
	if string(document) != want {
		t.Errorf("a stated version is not emitted inline\n got %s\nwant %s", document, want)
	}
}

func TestADropRecordsWhetherTheVersionWasTheServerDefault(t *testing.T) {
	recorded, err := documentOf(DropExtension{Extension: "hstore", From: &ExtensionDef{}})
	if err != nil {
		t.Fatalf("a drop recording the default is refused: %v", err)
	}

	want := `{"op":"drop_extension","extension":"hstore","from":{}}`
	if string(recorded) != want {
		t.Errorf("a drop at the server's default does not record an empty definition\n got %s\nwant %s",
			recorded, want)
	}
}

func TestTheBuilderRecordsThePriorVersionOfADrop(t *testing.T) {
	built := newSchema(nil, version, Up, ModeApply).
		Extension("hstore").
		Drop().Was("1.3").build.ops[0]

	want := DropExtension{Extension: "hstore", From: &ExtensionDef{Version: Release("1.3")}}

	assertSameBytes(t, built, want)
}

func TestADeclarationMayCreateAnExtension(t *testing.T) {
	recorded := 0
	s := newSchema(counting{recorded: &recorded}, version, Up, ModeApply)

	declare := func(ctx context.Context, s *Schema) error {
		return s.Extension("hstore").CreateVersion("1.4").Apply(ctx)
	}

	if err := declare(t.Context(), s); err != nil {
		t.Fatalf("a declaration could not create an extension: %v", err)
	}

	if recorded != 1 {
		t.Errorf("the declaration emitted %d operations, want 1", recorded)
	}
}

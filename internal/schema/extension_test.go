package schema_test

import (
	"strings"
	"testing"

	"github.com/tosunlab/migr/internal/schema"
)

func TestAnExtensionWithNoVersionAgreesWithEveryInstalledOne(t *testing.T) {
	defaulted := schema.Snapshot{Extensions: []schema.Extension{{Name: "hstore"}}}
	stated := schema.Snapshot{Extensions: []schema.Extension{{Name: "hstore",
		ExtensionDef: schema.ExtensionDef{Version: new("1.8")}}}}
	other := schema.Snapshot{Extensions: []schema.Extension{{Name: "hstore",
		ExtensionDef: schema.ExtensionDef{Version: new("1.4")}}}}

	if stated.Equal(other) {
		t.Error("two installs at different stated versions compare equal, so a diff would never see the version")
	}

	if !defaulted.Equal(stated) || !other.Equal(defaulted) {
		t.Error("an extension created with no version disagrees with the version a server reads it at")
	}

	if !stated.Equal(schema.Snapshot{Extensions: []schema.Extension{{Name: "hstore",
		ExtensionDef: schema.ExtensionDef{Version: new("1.8")}}}}) {
		t.Error("two installs at the same stated version compare unequal")
	}

	if !strings.Contains(schema.Render(defaulted), "default version") ||
		!strings.Contains(schema.Render(other), `version "1.4"`) {
		t.Errorf("the rendering hides the version:\n%s\n%s", schema.Render(defaulted), schema.Render(other))
	}
}

func TestExtensionsCompareInWhateverOrderTheyWereRead(t *testing.T) {
	one := schema.Snapshot{Extensions: []schema.Extension{{Name: "cube"}, {Name: "pgcrypto"}}}
	two := schema.Snapshot{Extensions: []schema.Extension{{Name: "pgcrypto"}, {Name: "cube"}}}

	if !one.Equal(two) {
		t.Error("the same extensions read in another order compare unequal")
	}

	if one.Equal(schema.Snapshot{Extensions: []schema.Extension{{Name: "cube"}}}) {
		t.Error("a schema missing an extension compares equal to one holding it")
	}
}

func TestAnExtensionSnapshotIsRefusedWhenNoServerCouldHoldIt(t *testing.T) {
	cases := map[string]schema.Snapshot{
		"no name":      {Extensions: []schema.Extension{{}}},
		"a name twice": {Extensions: []schema.Extension{{Name: "cube"}, {Name: "cube"}}},
		"an empty version": {Extensions: []schema.Extension{{Name: "cube",
			ExtensionDef: schema.ExtensionDef{Version: new("")}}}},
		"a padded version": {Extensions: []schema.Extension{{Name: "cube",
			ExtensionDef: schema.ExtensionDef{Version: new(" 1.5")}}}},
	}

	for name, snapshot := range cases {
		t.Run(name, func(t *testing.T) {
			if err := snapshot.Validate(); err == nil {
				t.Errorf("validated %+v", snapshot.Extensions)
			}
		})
	}

	shared := schema.Snapshot{
		Tables:     []schema.Table{{Name: "cube"}},
		Extensions: []schema.Extension{{Name: "cube"}},
	}
	if err := shared.Validate(); err != nil {
		t.Errorf("a table and an extension sharing a name were refused, and their namespaces are apart: %v", err)
	}
}

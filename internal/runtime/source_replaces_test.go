package runtime

import (
	"slices"
	"testing"

	"github.com/tosunlab/migr/internal/migration"
	"github.com/tosunlab/migr/internal/runtime/protocol"
)

func TestDeclaredByCarriesReplacesWhereADiscoveryDeclaresIt(t *testing.T) {
	into := migration.NewDeclarations()

	declaredBy(into, "20260301T000000", protocol.Discovered{
		Version:  "20260301T000000",
		Replaces: []string{"20260101T000000", "20260102T000000"},
	})

	if !slices.Equal(into.Replaces["20260301T000000"],
		[]string{"20260101T000000", "20260102T000000"}) {
		t.Errorf("declaredBy recorded replaces as %v", into.Replaces["20260301T000000"])
	}
}

func TestDeclaredByRecordsNoReplacesWhereADiscoveryDeclaresNone(t *testing.T) {
	into := migration.NewDeclarations()

	declaredBy(into, "20260301T000000", protocol.Discovered{Version: "20260301T000000"})

	if _, declaring := into.Replaces["20260301T000000"]; declaring {
		t.Errorf("a discovery declaring no squash was recorded as replacing %v",
			into.Replaces["20260301T000000"])
	}
}

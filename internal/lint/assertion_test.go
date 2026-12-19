package lint

import (
	"path/filepath"
	"strings"
	"testing"
)

// driverAsFindings returns the findings whose message names the driver.As rule.
func driverAsFindings(findings []Finding) []Finding {
	var out []Finding

	for _, f := range findings {
		if strings.Contains(f.Message, "driver.As") {
			out = append(out, f)
		}
	}

	return out
}

func TestAssertionRuleFlagsInterfaceAssertions(t *testing.T) {
	findings, err := Check(filepath.Join("testdata", "assert"))
	if err != nil {
		t.Fatalf("checking assert tree: %v", err)
	}

	asserts := driverAsFindings(findings)
	if len(asserts) != 4 {
		t.Fatalf("want 4 driver.As findings, got %d:\n%s", len(asserts), render(findings))
	}

	for _, f := range asserts {
		if !strings.HasSuffix(filepath.ToSlash(f.Path), "assert/consumer.go") {
			t.Errorf("finding outside the consumer or in an exempt file: %s", f)
		}
	}
}

func TestAssertionRuleIgnoresConcreteTypesAndExemptFiles(t *testing.T) {
	findings, err := Check(filepath.Join("testdata", "assert"))
	if err != nil {
		t.Fatalf("checking assert tree: %v", err)
	}

	for _, f := range driverAsFindings(findings) {
		if strings.Contains(f.Message, "LockBusyError") {
			t.Errorf("concrete type reported as an interface assertion: %s", f)
		}

		path := filepath.ToSlash(f.Path)
		if strings.Contains(path, "internal/driver/") || strings.HasSuffix(path, "_test.go") {
			t.Errorf("exempt file reported: %s", f)
		}
	}
}

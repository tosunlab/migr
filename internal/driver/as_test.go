package driver_test

import (
	"testing"

	"github.com/tosunlab/migr/internal/driver"
)

// sizer stands in for an optional driver interface in these tests.
type sizer interface {
	Size() int
}

// plainSizer implements sizer and is not a Declarer.
type plainSizer struct{}

func (plainSizer) Size() int { return 1 }

// declaringSizer implements sizer and declares only the names it lists.
type declaringSizer struct {
	plainSizer
	declared map[string]bool
}

func (d declaringSizer) Declares(name string) bool { return d.declared[name] }

func TestAsPlainValueAsserts(t *testing.T) {
	got, ok := driver.As[sizer](plainSizer{})
	if !ok {
		t.Fatal("As reported a plain implementer does not satisfy the interface")
	}

	if got.Size() != 1 {
		t.Fatalf("As returned the wrong value: Size() = %d", got.Size())
	}
}

func TestAsMissingImplementation(t *testing.T) {
	if _, ok := driver.As[sizer](struct{}{}); ok {
		t.Fatal("As claimed a non-implementer satisfies the interface")
	}
}

func TestAsDeclarerThatDeclares(t *testing.T) {
	v := declaringSizer{declared: map[string]bool{"sizer": true}}

	if _, ok := driver.As[sizer](v); !ok {
		t.Fatal("As rejected a declarer that declares the interface")
	}
}

func TestAsDeclarerThatDoesNotDeclare(t *testing.T) {
	v := declaringSizer{declared: map[string]bool{}}

	got, ok := driver.As[sizer](v)
	if ok {
		t.Fatal("As accepted a declarer that implements but does not declare the interface")
	}

	if got != nil {
		t.Fatal("As returned a non-nil value when it reported no match")
	}
}

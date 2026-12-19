package driver

import "reflect"

// Declarer is a value that names which optional interfaces it really implements, by Go interface name.
type Declarer interface {
	// Declares reports whether this value implements the optional interface of the given unqualified Go name.
	Declares(name string) bool
}

// As returns v as T when v implements T and, if v is a Declarer, declares T's unqualified Go name.
func As[T any](v any) (T, bool) {
	impl, ok := v.(T)
	if !ok {
		return impl, false
	}

	if declarer, asks := v.(Declarer); asks && !declarer.Declares(nameOf[T]()) {
		var zero T

		return zero, false
	}

	return impl, true
}

// nameOf returns the unqualified Go name of the interface type T, as a Declarer names it.
func nameOf[T any]() string {
	return reflect.TypeFor[T]().Name()
}

// Package python is the .py migration format, as far as the CLI is concerned.
//
// It holds the extension and the template `migr create --lang py` writes, and the
// renderer `migr diff` writes a generated migration with, and nothing else. Where
// internal/source/sql also holds a parser, this package has none and never will, for the
// reason internal/source/golang has none: a Python migration is read by the interpreter,
// and what comes back is IR over the wire rather than a file to parse.
//
// It lives here rather than beside the adapter in internal/runtime/python for one
// mechanical reason: internal/cli must import it, and depguard forbids internal/cli from
// importing anything under internal/runtime/ (invariant #1). The template and the renderer
// are the one part of the Python format the CLI legitimately owns, so they live under the
// prefix internal/cli is carved out of.
//
// It is a faithful port of internal/source/typescript: the same neutral chains, spelled
// the way the Python SDK spells them -- the methods recase to snake_case, the type
// constructors hang off t, a payload is a dict keyed as the IR keys it, and the terminal
// call is a plain call rather than an awaited one.
package python

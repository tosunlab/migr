// Package wire is the codec and framing of the driver plugin protocol, version 1.
//
// It is the one piece both halves of the protocol share: the host-side proxy in
// internal/driver/plugin and the plugin-side server in internal/driver/serve both speak through a
// [Peer] built here, and both encode and decode every value through the DTOs and the error registry
// here. docs/driver-protocol.md is the normative specification; this package is its reference
// implementation.
//
// The transport is line-delimited JSON-RPC 2.0, identical in framing to the runtime protocol
// (docs/protocol.md): one message per line on the plugin's stdin and stdout, UTF-8, no pretty
// printing, no byte-order mark, and a reader that accepts lines up to 16 MiB and refuses a longer
// one at the budget. stderr is log text the host forwards, never parsed.
//
// # Values
//
// Most Go values on the wire lack a faithful JSON form of their own -- unexported fields
// (capability.Verdict, capability.Set's facts), time.Duration and time.Time (history.Record,
// capture.Batch), an error field (driver.Lag, driver.LockBusyError), or a sealed interface
// (ir.Operation). For each, this package defines a data-transfer type whose JSON is explicit and a
// pair of conversions that round-trip the Go value through it. ir operations and schema snapshots
// keep their own canonical codecs (ir.Marshal, schema.Marshal), so what crosses the wire is byte
// for byte what a checksum covers.
//
// A value a driver may carry raw, possibly non-UTF-8 bytes in -- a row value, a query argument, a
// chunk or capture cursor -- crosses as a [Str]: a plain JSON string where its bytes are valid UTF-8
// and a {"b64":...} object where they are not, so a latin1 or binary value is not mangled into U+FFFD
// by the wire's JSON encoding. [Rows], [Query], [Change], [Batch] and [Sliced] are the DTOs built on it.
//
// # Errors
//
// A failure is a JSON-RPC error whose data carries the original message, the sentinels the error
// matches (so errors.Is answers across the boundary), the typed errors it carries with their fields
// (so errors.As reconstructs them), and the remedy attached to it. [Registry] holds every sentinel
// and typed error the engine tests across this boundary; [EncodeError] and [DecodeError] move an
// error through it.
//
// # Imports
//
// This package imports only the IR, schema, capability, history, capture, checksum, version and
// driver contracts and the standard library, because a generator copies it verbatim into the public
// SDK and it must compile there against nothing an application cannot have.
package wire

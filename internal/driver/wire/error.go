package wire

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/tosunlab/migr/internal/capture"
	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/history"
	"github.com/tosunlab/migr/internal/ir"
)

// ErrorData is what a driver error carries: its message, the sentinels it matches, the typed errors it carries, and its remedy.
type ErrorData struct {
	Message string       `json:"message"`
	Is      []string     `json:"is,omitempty"`
	As      []typedError `json:"as,omitempty"`
	Next    string       `json:"next,omitempty"`
}

// typedError is one typed error an error carries, named so the decoder rebuilds the right Go type.
type typedError struct {
	Type   string          `json:"type"`
	Fields json.RawMessage `json:"fields,omitempty"`
}

// sentinel pairs a wire name with the package sentinel it stands for, so errors.Is answers across the boundary.
type sentinel struct {
	name string
	err  error
}

// sentinels are every sentinel the engine tests across this boundary, in a fixed order for determinism.
var sentinels = []sentinel{
	{"ErrUnsupported", driver.ErrUnsupported},
	{"ErrNotReadOnly", driver.ErrNotReadOnly},
	{"ErrNeedsSession", driver.ErrNeedsSession},
	{"ErrLockTimeout", driver.ErrLockTimeout},
	{"ErrStatementLockTimeout", driver.ErrStatementLockTimeout},
	{"ErrNoDatabase", driver.ErrNoDatabase},
	{"history.ErrNoTable", history.ErrNoTable},
	{"history.ErrCorrupt", history.ErrCorrupt},
	{"history.ErrIncomplete", history.ErrIncomplete},
	{"capture.ErrUnsupported", capture.ErrUnsupported},
	{"ir.ErrIrreversible", ir.ErrIrreversible},
	{"context.Canceled", context.Canceled},
	{"context.DeadlineExceeded", context.DeadlineExceeded},
}

// EncodeError renders an error as the data a JSON-RPC error carries, or nil for a nil error.
func EncodeError(err error) *ErrorData {
	if err == nil {
		return nil
	}

	return &ErrorData{Message: err.Error(), Is: matchedSentinels(err), As: matchedTyped(err), Next: nextOf(err)}
}

// matchedSentinels lists the registered sentinel names this error matches, in registry order.
func matchedSentinels(err error) []string {
	var names []string

	for _, s := range sentinels {
		if errors.Is(err, s.err) {
			names = append(names, s.name)
		}
	}

	return names
}

// sentinelByName returns the registered sentinel of a name, and nil for one this build does not know.
func sentinelByName(name string) error {
	for _, s := range sentinels {
		if s.name == name {
			return s.err
		}
	}

	return nil
}

// DecodeError rebuilds an error whose message, sentinels, typed errors and remedy are the plugin's.
func DecodeError(data json.RawMessage) error {
	if len(data) == 0 {
		return nil
	}

	var d ErrorData
	if err := json.Unmarshal(data, &d); err != nil {
		return errors.New(string(data))
	}

	return ErrDataToError(&d)
}

// ErrDataToError rebuilds an error from already-decoded data, and nil where there is none.
func ErrDataToError(d *ErrorData) error {
	if d == nil {
		return nil
	}

	var wrapped []error

	for _, name := range d.Is {
		if s := sentinelByName(name); s != nil {
			wrapped = append(wrapped, s)
		}
	}

	for _, t := range d.As {
		if e := decodeTyped(t); e != nil {
			wrapped = append(wrapped, e)
		}
	}

	return withRemedy(&carried{message: d.Message, wrapped: wrapped}, d.Next)
}

// withRemedy returns err wrapped so its remedy survives, and err itself where there is none.
func withRemedy(err error, next string) error {
	if next == "" {
		return err
	}

	return &remedied{err: err, next: next}
}

// carried is a rebuilt error: its own message, and the sentinels and typed errors it wraps.
type carried struct {
	message string
	wrapped []error
}

// Error reports the plugin's message, unchanged.
func (c *carried) Error() string {
	return c.message
}

// Unwrap reports the wrapped sentinels and typed errors, so errors.Is and errors.As answer as they did.
func (c *carried) Unwrap() []error {
	return c.wrapped
}

// remedied attaches a plugin error's remedy to it, so the host's remedy.Of finds it.
type remedied struct {
	err  error
	next string
}

// Error reports the underlying message, the remedy being rendered apart from it.
func (r *remedied) Error() string {
	return r.err.Error()
}

// Next reports what the plugin said to do next.
func (r *remedied) Next() string {
	return r.next
}

// Unwrap returns the underlying error, so errors.Is and errors.As see through the remedy.
func (r *remedied) Unwrap() error {
	return r.err
}

// nextOf returns the outermost remedy in err's chain, mirroring remedy.Of without importing it.
func nextOf(err error) string {
	type nexter interface{ Next() string }

	for err != nil {
		var n nexter
		if !errors.As(err, &n) {
			return ""
		}

		if next := n.Next(); next != "" {
			return next
		}

		err = errors.Unwrap(n.(error))
	}

	return ""
}

// unsupportedFields carries a driver.UnsupportedError's own fields.
type unsupportedFields struct {
	Driver string `json:"driver"`
	Kind   string `json:"kind"`
	Reason string `json:"reason"`
}

// needsSessionFields carries a driver.NeedsSessionError's own fields.
type needsSessionFields struct {
	Driver string `json:"driver"`
	Kind   string `json:"kind"`
	Reason string `json:"reason"`
}

// holderFields carries a driver.LockHolder's own fields.
type holderFields struct {
	Process     string `json:"process"`
	Application string `json:"application,omitempty"`
	Elapsed     int64  `json:"elapsed_ns,omitempty"`
	Measured    string `json:"measured,omitempty"`
}

// lockBusyFields carries a driver.LockBusyError's own fields.
type lockBusyFields struct {
	Driver       string        `json:"driver"`
	Wait         int64         `json:"wait_ns"`
	Holder       *holderFields `json:"holder,omitempty"`
	Unidentified string        `json:"unidentified,omitempty"`
	Cause        string        `json:"cause,omitempty"`
}

// corruptFields carries a history.CorruptError's own fields.
type corruptFields struct {
	Table   string `json:"table"`
	Version string `json:"version"`
	Batch   int64  `json:"batch"`
	Ordinal int32  `json:"ordinal"`
	Field   string `json:"field"`
	Cause   string `json:"cause,omitempty"`
}

// incompleteFields carries a history.IncompleteError's own fields.
type incompleteFields struct {
	Version string `json:"version"`
	Field   string `json:"field"`
	Detail  string `json:"detail"`
}

// matchedTyped captures every registered typed error this error carries, in registry order.
func matchedTyped(err error) []typedError {
	var out []typedError

	if u := new(driver.UnsupportedError); errors.As(err, &u) {
		out = append(out, typed("UnsupportedError", unsupportedFields{Driver: u.Driver, Kind: string(u.Kind), Reason: u.Reason}))
	}

	if n := new(driver.NeedsSessionError); errors.As(err, &n) {
		out = append(out, typed("NeedsSessionError", needsSessionFields{Driver: n.Driver, Kind: string(n.Kind), Reason: n.Reason}))
	}

	if l := new(driver.LockBusyError); errors.As(err, &l) {
		out = append(out, typed("LockBusyError", lockBusyOf(l)))
	}

	if c := new(history.CorruptError); errors.As(err, &c) {
		out = append(out, typed("CorruptError", corruptOf(c)))
	}

	if i := new(history.IncompleteError); errors.As(err, &i) {
		out = append(out, typed("IncompleteError", incompleteFields{Version: i.Version, Field: i.Field, Detail: i.Detail}))
	}

	return out
}

// typed marshals one typed error's fields, dropping the entry where its fields cannot be encoded.
func typed(name string, fields any) typedError {
	encoded, err := json.Marshal(fields)
	if err != nil {
		return typedError{Type: name}
	}

	return typedError{Type: name, Fields: encoded}
}

// lockBusyOf renders a lock-busy error's fields, holder and cause included.
func lockBusyOf(l *driver.LockBusyError) lockBusyFields {
	fields := lockBusyFields{Driver: l.Driver, Wait: int64(l.Wait), Unidentified: l.Unidentified}

	if l.Holder != nil {
		fields.Holder = &holderFields{Process: l.Holder.Process, Application: l.Holder.Application,
			Elapsed: int64(l.Holder.Elapsed), Measured: l.Holder.Measured}
	}

	if l.Err != nil {
		fields.Cause = l.Err.Error()
	}

	return fields
}

// corruptOf renders a corrupt-row error's fields, cause included.
func corruptOf(c *history.CorruptError) corruptFields {
	fields := corruptFields{Table: c.Table, Version: c.Version, Batch: c.Batch, Ordinal: c.Ordinal, Field: c.Field}
	if c.Err != nil {
		fields.Cause = c.Err.Error()
	}

	return fields
}

// decodeTyped rebuilds one typed error from its name and fields, or nil for one this build does not know.
func decodeTyped(t typedError) error {
	switch t.Type {
	case "UnsupportedError":
		var f unsupportedFields
		decodeFields(t.Fields, &f)

		return &driver.UnsupportedError{Driver: f.Driver, Kind: ir.Kind(f.Kind), Reason: f.Reason}
	case "NeedsSessionError":
		var f needsSessionFields
		decodeFields(t.Fields, &f)

		return &driver.NeedsSessionError{Driver: f.Driver, Kind: ir.Kind(f.Kind), Reason: f.Reason}
	case "LockBusyError":
		var f lockBusyFields
		decodeFields(t.Fields, &f)

		return lockBusyFrom(f)
	case "CorruptError":
		var f corruptFields
		decodeFields(t.Fields, &f)

		return &history.CorruptError{Table: f.Table, Version: f.Version, Batch: f.Batch,
			Ordinal: f.Ordinal, Field: f.Field, Err: causeFrom(f.Cause)}
	case "IncompleteError":
		var f incompleteFields
		decodeFields(t.Fields, &f)

		return &history.IncompleteError{Version: f.Version, Field: f.Field, Detail: f.Detail}
	default:
		return nil
	}
}

// decodeFields reads one typed error's fields, leaving the target zero where there are none.
func decodeFields(data json.RawMessage, target any) {
	if len(data) == 0 {
		return
	}

	_ = json.Unmarshal(data, target)
}

// lockBusyFrom rebuilds a lock-busy error from its fields, holder and cause included.
func lockBusyFrom(f lockBusyFields) error {
	busy := &driver.LockBusyError{Driver: f.Driver, Wait: time.Duration(f.Wait),
		Unidentified: f.Unidentified, Err: causeFrom(f.Cause)}

	if f.Holder != nil {
		busy.Holder = &driver.LockHolder{Process: f.Holder.Process, Application: f.Holder.Application,
			Elapsed: time.Duration(f.Holder.Elapsed), Measured: f.Holder.Measured}
	}

	return busy
}

// causeFrom rebuilds an inner cause from its message, and nil where there was none.
func causeFrom(message string) error {
	if message == "" {
		return nil
	}

	return errors.New(message)
}

// ErrorFrom turns a JSON-RPC error into a Go error, mapping cancellation back to a context error.
func ErrorFrom(rpcErr *RPCError) error {
	if rpcErr == nil {
		return nil
	}

	if rpcErr.Code == CodeCanceled {
		return context.Canceled
	}

	if decoded := DecodeError(rpcErr.Data); decoded != nil {
		return decoded
	}

	return errors.New(rpcErr.Message)
}

// ToRPCError renders a Go error as a JSON-RPC error, as a bare cancellation only when ctx itself was canceled.
func ToRPCError(ctx context.Context, err error) *RPCError {
	if err == nil {
		return nil
	}

	if cause := ctx.Err(); cause != nil && errors.Is(err, cause) {
		return &RPCError{Code: CodeCanceled, Message: err.Error()}
	}

	data, marshalErr := json.Marshal(EncodeError(err))
	if marshalErr != nil {
		return &RPCError{Code: CodeInternal, Message: err.Error()}
	}

	return &RPCError{Code: CodeDriver, Message: err.Error(), Data: data}
}

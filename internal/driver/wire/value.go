package wire

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/tosunlab/migr/internal/capability"
	"github.com/tosunlab/migr/internal/checksum"
	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/history"
	"github.com/tosunlab/migr/internal/ir"
	"github.com/tosunlab/migr/internal/schema"
)

// EncodeOp renders one operation in the IR's own canonical form.
func EncodeOp(op ir.Operation) (json.RawMessage, error) {
	encoded, err := ir.Marshal(op)
	if err != nil {
		return nil, fmt.Errorf("encoding an operation: %w", err)
	}

	return encoded, nil
}

// DecodeOp reads one operation from its canonical form.
func DecodeOp(data json.RawMessage) (ir.Operation, error) {
	op, err := ir.UnmarshalOperation(data)
	if err != nil {
		return nil, fmt.Errorf("decoding an operation: %w", err)
	}

	return op, nil
}

// EncodeOps renders an operation list in the IR's own canonical form.
func EncodeOps(ops ir.Operations) (json.RawMessage, error) {
	encoded, err := ir.Marshal(ops)
	if err != nil {
		return nil, fmt.Errorf("encoding operations: %w", err)
	}

	return encoded, nil
}

// DecodeOps reads an operation list from its canonical form.
func DecodeOps(data json.RawMessage) (ir.Operations, error) {
	var ops ir.Operations
	if err := json.Unmarshal(data, &ops); err != nil {
		return nil, fmt.Errorf("decoding operations: %w", err)
	}

	return ops, nil
}

// EncodeSnapshot renders a schema snapshot in its own canonical form.
func EncodeSnapshot(s *schema.Snapshot) (json.RawMessage, error) {
	if s == nil {
		return nil, nil
	}

	encoded, err := schema.Marshal(*s)
	if err != nil {
		return nil, err
	}

	return encoded, nil
}

// DecodeSnapshot reads a schema snapshot from its canonical form, and nil where there was none.
func DecodeSnapshot(data json.RawMessage) (*schema.Snapshot, error) {
	if len(data) == 0 || string(data) == "null" {
		return nil, nil
	}

	snap, err := schema.Unmarshal(data)
	if err != nil {
		return nil, err
	}

	return &snap, nil
}

// Verdict is a capability verdict on the wire, carrying the fields capability.Verdict keeps unexported.
type Verdict struct {
	Support    string `json:"support"`
	Strategy   string `json:"strategy,omitempty"`
	Reason     string `json:"reason,omitempty"`
	Lock       string `json:"lock_impact"`
	Lowest     string `json:"lowest,omitempty"`
	Condition  string `json:"condition,omitempty"`
	Referenced string `json:"referenced,omitempty"`
}

// VerdictOf renders a capability verdict, its lowered cost and referenced cost included.
func VerdictOf(v capability.Verdict) Verdict {
	return Verdict{
		Support:    string(v.Support()),
		Strategy:   v.Strategy(),
		Reason:     v.Reason(),
		Lock:       string(v.Lock()),
		Lowest:     string(v.Lowest()),
		Condition:  v.Condition(),
		Referenced: string(v.Referenced()),
	}
}

// Value rebuilds a capability verdict from the wire, through the constructors that set its fields.
func (v Verdict) Value() capability.Verdict {
	base := v.base()

	if v.Condition != "" {
		base = base.Unless(capability.LockImpact(v.Lowest), v.Condition)
	}

	if v.Referenced != "" {
		base = base.Referencing(capability.LockImpact(v.Referenced))
	}

	return base
}

// base rebuilds the verdict's support-and-lock core before its conditions are reapplied.
func (v Verdict) base() capability.Verdict {
	switch capability.Support(v.Support) {
	case capability.SupportNative:
		return capability.Native(capability.LockImpact(v.Lock))
	case capability.SupportEmulated:
		return capability.Emulated(v.Strategy, capability.LockImpact(v.Lock))
	default:
		return capability.Unsupported(v.Reason)
	}
}

// Record is a history record on the wire, carrying the checksum as the text a history row stores.
type Record struct {
	Batch         int64         `json:"batch"`
	Ordinal       int32         `json:"ordinal"`
	Version       string        `json:"version"`
	Name          string        `json:"name"`
	Direction     string        `json:"direction"`
	Outcome       string        `json:"outcome"`
	Checksum      string        `json:"checksum,omitempty"`
	AppliedAt     time.Time     `json:"applied_at"`
	Duration      time.Duration `json:"duration_ns"`
	LastStatement int32         `json:"last_statement,omitempty"`
	Error         string        `json:"error,omitempty"`
	Driver        string        `json:"driver"`
	Runtime       string        `json:"runtime"`
	EngineVersion string        `json:"engine_version"`
	IRVersion     int32         `json:"ir_version"`
}

// RecordOf renders a history record, its checksum as the canonical text unless it was never computed.
func RecordOf(r history.Record) Record {
	return Record{
		Batch:         r.Batch,
		Ordinal:       r.Ordinal,
		Version:       r.Version,
		Name:          r.Name,
		Direction:     string(r.Direction),
		Outcome:       string(r.Outcome),
		Checksum:      checksumText(r.Checksum),
		AppliedAt:     r.AppliedAt,
		Duration:      r.Duration,
		LastStatement: r.LastStatement,
		Error:         r.Error,
		Driver:        r.Driver,
		Runtime:       r.Runtime,
		EngineVersion: r.EngineVersion,
		IRVersion:     r.IRVersion,
	}
}

// Value rebuilds a history record from the wire, parsing the checksum text back.
func (r Record) Value() (history.Record, error) {
	sum, err := checksumOf(r.Checksum)
	if err != nil {
		return history.Record{}, err
	}

	return history.Record{
		Batch:         r.Batch,
		Ordinal:       r.Ordinal,
		Version:       r.Version,
		Name:          r.Name,
		Direction:     ir.Direction(r.Direction),
		Outcome:       history.Outcome(r.Outcome),
		Checksum:      sum,
		AppliedAt:     r.AppliedAt,
		Duration:      r.Duration,
		LastStatement: r.LastStatement,
		Error:         r.Error,
		Driver:        r.Driver,
		Runtime:       r.Runtime,
		EngineVersion: r.EngineVersion,
		IRVersion:     r.IRVersion,
	}, nil
}

// checksumText renders a checksum as the text a history row stores, and empty where none was computed.
func checksumText(c checksum.Checksum) string {
	if c.Zero() {
		return ""
	}

	return c.String()
}

// checksumOf parses recorded checksum text, and the zero checksum from empty text.
func checksumOf(text string) (checksum.Checksum, error) {
	if text == "" {
		return checksum.Checksum{}, nil
	}

	sum, err := checksum.Parse(text)
	if err != nil {
		return checksum.Checksum{}, fmt.Errorf("decoding a recorded checksum: %w", err)
	}

	return sum, nil
}

// Slice is a chunk of a data operation on the wire, carrying its operation in canonical form.
type Slice struct {
	Op    json.RawMessage `json:"op"`
	Key   []Str           `json:"key,omitempty"`
	After []Str           `json:"after,omitempty"`
	Rows  int             `json:"rows"`
}

// SliceOf renders a data-operation chunk.
func SliceOf(s driver.Slice) (Slice, error) {
	op, err := EncodeOp(s.Op)
	if err != nil {
		return Slice{}, err
	}

	return Slice{Op: op, Key: Strs(s.Key), After: Strs(s.After), Rows: s.Rows}, nil
}

// Value rebuilds a data-operation chunk from the wire.
func (s Slice) Value() (driver.Slice, error) {
	op, err := DecodeOp(s.Op)
	if err != nil {
		return driver.Slice{}, err
	}

	return driver.Slice{Op: op, Key: Strings(s.Key), After: Strings(s.After), Rows: s.Rows}, nil
}

// Shadow is a shadow-table description on the wire, carrying its operations in canonical form.
type Shadow struct {
	Table   string          `json:"table"`
	Shadow  string          `json:"shadow"`
	Retired string          `json:"retired"`
	Key     []Str           `json:"key,omitempty"`
	Ops     json.RawMessage `json:"ops,omitempty"`
}

// ShadowOf renders a shadow-table description.
func ShadowOf(s driver.Shadow) (Shadow, error) {
	ops, err := EncodeOps(s.Ops)
	if err != nil {
		return Shadow{}, err
	}

	return Shadow{Table: s.Table, Shadow: s.Shadow, Retired: s.Retired, Key: Strs(s.Key), Ops: ops}, nil
}

// Value rebuilds a shadow-table description from the wire.
func (s Shadow) Value() (driver.Shadow, error) {
	ops, err := DecodeOps(s.Ops)
	if err != nil {
		return driver.Shadow{}, err
	}

	return driver.Shadow{Table: s.Table, Shadow: s.Shadow, Retired: s.Retired, Key: Strings(s.Key), Ops: ops}, nil
}

// Lag is one replica's lag on the wire, carrying the reason it could not be read as an encoded error.
type Lag struct {
	Replica string        `json:"replica"`
	Behind  time.Duration `json:"behind_ns"`
	Err     *ErrorData    `json:"err,omitempty"`
}

// LagOf renders one replica's lag, its reason included where it has one.
func LagOf(l driver.Lag) Lag {
	return Lag{Replica: l.Replica, Behind: l.Behind, Err: EncodeError(l.Err)}
}

// Value rebuilds one replica's lag from the wire.
func (l Lag) Value() driver.Lag {
	return driver.Lag{Replica: l.Replica, Behind: l.Behind, Err: ErrDataToError(l.Err)}
}

// LagsOf renders every replica's lag.
func LagsOf(lags []driver.Lag) []Lag {
	out := make([]Lag, len(lags))
	for i, l := range lags {
		out[i] = LagOf(l)
	}

	return out
}

// Values rebuilds every replica's lag from the wire.
func Values(lags []Lag) []driver.Lag {
	out := make([]driver.Lag, len(lags))
	for i, l := range lags {
		out[i] = l.Value()
	}

	return out
}

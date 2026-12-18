package wire

import (
	"encoding/json"

	"github.com/tosunlab/migr/internal/capability"
	"github.com/tosunlab/migr/internal/capture"
	"github.com/tosunlab/migr/internal/driver"
	"github.com/tosunlab/migr/internal/history"
)

// InitializeParams is the handshake's request: the versions the host speaks and the driver's settings.
type InitializeParams struct {
	ProtocolVersions []int          `json:"protocolVersions"`
	Options          driver.Options `json:"options"`
}

// InitializeResult is the handshake's reply: the chosen version, the driver's name and what it is.
type InitializeResult struct {
	ProtocolVersion int            `json:"protocolVersion"`
	Name            string         `json:"name"`
	Interfaces      []string       `json:"interfaces,omitempty"`
	Lexicon         driver.Lexicon `json:"lexicon"`
}

// CompileParams names one operation to compile without a session.
type CompileParams struct {
	Op json.RawMessage `json:"op"`
}

// StatementsResult carries the statements an operation compiled to.
type StatementsResult struct {
	Statements []driver.Statement `json:"statements"`
}

// OpenParams names the database to open a session on.
type OpenParams struct {
	DSN string `json:"dsn"`
}

// OpenResult is everything a new session answers at once, served from the proxy's memory thereafter.
type OpenResult struct {
	Conn          string           `json:"conn"`
	ServerVersion string           `json:"serverVersion"`
	Catalog       string           `json:"catalog,omitempty"`
	Capabilities  capability.Facts `json:"capabilities"`
	Interfaces    []string         `json:"interfaces,omitempty"`
	Stores        StoreInterfaces  `json:"stores"`
}

// StoreInterfaces are the optional interfaces each of a session's two history stores implements.
type StoreInterfaces struct {
	History []string `json:"history,omitempty"`
	Seeds   []string `json:"seeds,omitempty"`
}

// CaptureParams names the database and the tables to open a change stream on.
type CaptureParams struct {
	DSN     string          `json:"dsn"`
	Request capture.Request `json:"request"`
}

// CaptureResult names the stream handle and the position it began reading at.
type CaptureResult struct {
	Stream string           `json:"stream"`
	Start  capture.Position `json:"start"`
}

// ScratchDSNParams names the directory a throwaway database is created inside.
type ScratchDSNParams struct {
	Dir string `json:"dir"`
}

// ScratchDSNResult carries the connection string of the throwaway database.
type ScratchDSNResult struct {
	DSN string `json:"dsn"`
}

// CompileChunkParams names the data operation and the key its chunks page through.
type CompileChunkParams struct {
	Op  json.RawMessage `json:"op"`
	Key []string        `json:"key,omitempty"`
}

// ExecParams names the statement to run and the session or transaction to run it on.
type ExecParams struct {
	Conn      string           `json:"conn"`
	Tx        string           `json:"tx,omitempty"`
	Statement driver.Statement `json:"statement"`
}

// QueryParams names the read to run and the session or transaction to run it on.
type QueryParams struct {
	Conn  string `json:"conn"`
	Tx    string `json:"tx,omitempty"`
	Query Query  `json:"query"`
}

// RowsResult carries what a read returned.
type RowsResult struct {
	Rows Rows `json:"rows"`
}

// PerformResult carries how many rows a statement a migration sent changed.
type PerformResult struct {
	RowsAffected int64 `json:"rowsAffected"`
}

// ConnRef names the session a method acts on, and the transaction where it has one open.
type ConnRef struct {
	Conn string `json:"conn"`
	Tx   string `json:"tx,omitempty"`
}

// SnapshotResult carries a schema snapshot in canonical form.
type SnapshotResult struct {
	Snapshot json.RawMessage `json:"snapshot"`
}

// LockResult names the lock handle a release acts on.
type LockResult struct {
	Lock string `json:"lock"`
}

// LockParams names the session to take the migration lock on.
type LockParams struct {
	Conn string `json:"conn"`
}

// UnlockParams names the lock handle to release.
type UnlockParams struct {
	Lock string `json:"lock"`
}

// BeginResult names the transaction handle a run opened.
type BeginResult struct {
	Tx string `json:"tx"`
}

// EndParams names the transaction to end and whether to commit it.
type EndParams struct {
	Tx     string `json:"tx"`
	Commit bool   `json:"commit"`
}

// ResolveParams names the operation to resolve a capability verdict for, on one session.
type ResolveParams struct {
	Conn string          `json:"conn"`
	Op   json.RawMessage `json:"op"`
}

// VerdictResult carries one capability verdict.
type VerdictResult struct {
	Verdict Verdict `json:"verdict"`
}

// OpParams names one operation to act on, on one session or transaction.
type OpParams struct {
	Conn string          `json:"conn"`
	Tx   string          `json:"tx,omitempty"`
	Op   json.RawMessage `json:"op"`
}

// AssessParams names the operation and the verdict a session confirms or leaves unchanged.
type AssessParams struct {
	Conn    string          `json:"conn"`
	Tx      string          `json:"tx,omitempty"`
	Op      json.RawMessage `json:"op"`
	Verdict Verdict         `json:"verdict"`
}

// RewriteParams names the operation to find a safer rewrite for, on one session.
type RewriteParams struct {
	Conn string          `json:"conn"`
	Op   json.RawMessage `json:"op"`
}

// RewriteResult carries a safer rewrite and whether the server had one.
type RewriteResult struct {
	Rewrite driver.Rewrite `json:"rewrite"`
	OK      bool           `json:"ok"`
}

// ChunkParams names the chunk to run inside one transaction.
type ChunkParams struct {
	Conn  string `json:"conn"`
	Tx    string `json:"tx,omitempty"`
	Slice Slice  `json:"slice"`
}

// SlicedResult carries what one chunk did and where the next starts.
type SlicedResult struct {
	Sliced Sliced `json:"sliced"`
}

// RepairParams names the statement to repair, how it failed, and when the repair is asked for.
type RepairParams struct {
	Conn      string           `json:"conn"`
	Tx        string           `json:"tx,omitempty"`
	Op        json.RawMessage  `json:"op"`
	Statement driver.Statement `json:"statement"`
	When      string           `json:"when"`
	Cause     *ErrorData       `json:"cause,omitempty"`
}

// RepairedResult carries what a repair did.
type RepairedResult struct {
	Repaired driver.Repaired `json:"repaired"`
}

// InvalidIndexesResult carries the unusable indexes a failed concurrent build left.
type InvalidIndexesResult struct {
	Indexes []driver.InvalidIndex `json:"indexes,omitempty"`
}

// TableSizeParams names the table whose storage is measured, on one session.
type TableSizeParams struct {
	Conn  string `json:"conn"`
	Tx    string `json:"tx,omitempty"`
	Table string `json:"table"`
}

// TableSizeResult carries a table's bytes and whether it exists.
type TableSizeResult struct {
	Size int64 `json:"size"`
	OK   bool  `json:"ok"`
}

// LagsResult carries every replica's lag.
type LagsResult struct {
	Lags []Lag `json:"lags,omitempty"`
}

// CaptureResourcesResult carries every change-stream resource the server holds for migr.
type CaptureResourcesResult struct {
	Resources []driver.CaptureResource `json:"resources,omitempty"`
}

// ReleaseCaptureParams names the change-stream resource to release.
type ReleaseCaptureParams struct {
	Conn string `json:"conn"`
	Tx   string `json:"tx,omitempty"`
	Name string `json:"name"`
}

// ShadowParams names one shadow-table description to act on, on one session or transaction.
type ShadowParams struct {
	Conn   string `json:"conn"`
	Tx     string `json:"tx,omitempty"`
	Shadow Shadow `json:"shadow"`
}

// CopyChunkParams names a copy chunk's bounds within a shadow-table migration.
type CopyChunkParams struct {
	Conn   string `json:"conn"`
	Tx     string `json:"tx,omitempty"`
	Shadow Shadow `json:"shadow"`
	After  []Str  `json:"after,omitempty"`
	Rows   int    `json:"rows"`
}

// ApplyChangesParams names the captured changes to write to a shadow.
type ApplyChangesParams struct {
	Conn    string   `json:"conn"`
	Tx      string   `json:"tx,omitempty"`
	Shadow  Shadow   `json:"shadow"`
	Changes []Change `json:"changes,omitempty"`
}

// CutoverParams names the shadow to cut over and the callback that catches it up under the lock.
type CutoverParams struct {
	Conn    string `json:"conn"`
	Tx      string `json:"tx,omitempty"`
	Shadow  Shadow `json:"shadow"`
	CatchUp string `json:"catchUp"`
}

// StoreRef names which of a session's two stores a method acts on, in the transaction where it has one.
type StoreRef struct {
	Conn  string `json:"conn"`
	Store string `json:"store"`
	Tx    string `json:"tx,omitempty"`
}

// RecordParams names the record to write and the store and transaction to write it in.
type RecordParams struct {
	Conn   string `json:"conn"`
	Store  string `json:"store"`
	Tx     string `json:"tx,omitempty"`
	Record Record `json:"record"`
}

// RecordsResult carries every recorded run.
type RecordsResult struct {
	Records []Record `json:"records,omitempty"`
}

// LatestResult carries the most recent run and whether there has been one.
type LatestResult struct {
	Record Record `json:"record"`
	Exists bool   `json:"exists"`
}

// MarkFailedParams names the failed run to append and why it failed.
type MarkFailedParams struct {
	Conn   string     `json:"conn"`
	Store  string     `json:"store"`
	Tx     string     `json:"tx,omitempty"`
	Record Record     `json:"record"`
	Cause  *ErrorData `json:"cause,omitempty"`
}

// MarkDirtyParams names the run that failed partway, the statement it reached, and why it failed.
type MarkDirtyParams struct {
	Conn          string     `json:"conn"`
	Store         string     `json:"store"`
	Tx            string     `json:"tx,omitempty"`
	Record        Record     `json:"record"`
	LastStatement int32      `json:"lastStatement"`
	Cause         *ErrorData `json:"cause,omitempty"`
}

// MarkResolvedParams names the run an operator settled and the reason they gave.
type MarkResolvedParams struct {
	Conn   string `json:"conn"`
	Store  string `json:"store"`
	Tx     string `json:"tx,omitempty"`
	Record Record `json:"record"`
	Reason string `json:"reason"`
}

// SaveCheckpointParams names the checkpoint to save in the transaction of the chunk it names.
type SaveCheckpointParams struct {
	Conn       string             `json:"conn"`
	Store      string             `json:"store"`
	Tx         string             `json:"tx,omitempty"`
	Checkpoint history.Checkpoint `json:"checkpoint"`
}

// CheckpointsResult carries every checkpoint recorded.
type CheckpointsResult struct {
	Checkpoints []history.Checkpoint `json:"checkpoints,omitempty"`
}

// ClearCheckpointParams names the migration and direction whose checkpoint is removed.
type ClearCheckpointParams struct {
	Conn      string `json:"conn"`
	Store     string `json:"store"`
	Tx        string `json:"tx,omitempty"`
	Version   string `json:"version"`
	Direction string `json:"direction"`
}

// RecordReleaseParams names the release to record in the transaction of the batch's first row.
type RecordReleaseParams struct {
	Conn    string          `json:"conn"`
	Store   string          `json:"store"`
	Tx      string          `json:"tx,omitempty"`
	Release history.Release `json:"release"`
}

// ReleasesResult carries every release recorded.
type ReleasesResult struct {
	Releases []history.Release `json:"releases,omitempty"`
}

// ShadowStateParams names the shadow-table state to write in one transaction.
type ShadowStateParams struct {
	Conn  string              `json:"conn"`
	Store string              `json:"store"`
	Tx    string              `json:"tx,omitempty"`
	State history.ShadowState `json:"state"`
}

// VersionParams names the migration a shadow-table method acts on.
type VersionParams struct {
	Conn    string `json:"conn"`
	Store   string `json:"store"`
	Tx      string `json:"tx,omitempty"`
	Version string `json:"version"`
}

// ShadowStatesResult carries every shadow-table state recorded.
type ShadowStatesResult struct {
	States []history.ShadowState `json:"states,omitempty"`
}

// StreamParams names the change stream a method acts on.
type StreamParams struct {
	Stream string `json:"stream"`
}

// BatchResult carries the changes a stream read and where the log stands after them.
type BatchResult struct {
	Batch Batch `json:"batch"`
}

// AcknowledgeParams names the stream and the position every change before which is recorded applied.
type AcknowledgeParams struct {
	Stream  string           `json:"stream"`
	Through capture.Position `json:"through"`
}

// CatchUpParams names the cutover callback the plugin is asking the host to run.
type CatchUpParams struct {
	CatchUp string `json:"catchUp"`
}

// LogParams is one structured log line the plugin sends the host to record.
type LogParams struct {
	Level   string            `json:"level"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields,omitempty"`
}

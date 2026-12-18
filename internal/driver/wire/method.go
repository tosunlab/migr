package wire

// Version is the protocol version this build of the codec speaks.
const Version = 1

// The two methods the session is made of.
const (
	MethodInitialize = "initialize"
	MethodShutdown   = "shutdown"
)

// The driver-level methods, which need no session.
const (
	MethodCompile      = "Driver.Compile"
	MethodOpen         = "Driver.Open"
	MethodCapture      = "Driver.Capture"
	MethodScratchDSN   = "Scratcher.ScratchDSN"
	MethodCompileChunk = "ChunkCompiler.CompileChunk"
)

// The session methods every open connection answers.
const (
	MethodExec       = "Conn.Exec"
	MethodQuery      = "Conn.Query"
	MethodPerform    = "Conn.Perform"
	MethodIntrospect = "Conn.Introspect"
	MethodLock       = "Conn.Lock"
	MethodUnlock     = "Conn.Unlock"
	MethodBegin      = "Conn.Begin"
	MethodEnd        = "Conn.End"
	MethodCloseConn  = "Conn.Close"
	MethodResolve    = "Set.Resolve"
)

// The optional session methods, served only where the plugin declared the interface.
const (
	MethodExpand           = "Expander.Expand"
	MethodAssess           = "Assessor.Assess"
	MethodRewrite          = "Rewriter.Rewrite"
	MethodChunk            = "Chunker.Chunk"
	MethodRepair           = "Repairer.Repair"
	MethodInvalidIndexes   = "InvalidIndexReader.InvalidIndexes"
	MethodTableSize        = "Sizer.TableSize"
	MethodReplicaLag       = "LagReader.ReplicaLag"
	MethodCaptureResources = "CaptureKeeper.CaptureResources"
	MethodReleaseCapture   = "CaptureKeeper.ReleaseCapture"
)

// The shadow-table methods, served only where the plugin declared the Shadower interface.
const (
	MethodShadows      = "Shadower.Shadows"
	MethodAdmits       = "Shadower.Admits"
	MethodCreateShadow = "Shadower.CreateShadow"
	MethodCopyChunk    = "Shadower.CopyChunk"
	MethodApplyChanges = "Shadower.ApplyChanges"
	MethodCutover      = "Shadower.Cutover"
	MethodDropShadow   = "Shadower.DropShadow"
	MethodDropRetired  = "Shadower.DropRetired"
)

// The history-store methods, acting on the history or the seeds store of one connection.
const (
	MethodEnsure          = "Store.Ensure"
	MethodRecord          = "Store.Record"
	MethodList            = "Store.List"
	MethodLatest          = "Store.Latest"
	MethodMarkFailed      = "Store.MarkFailed"
	MethodMarkDirty       = "Store.MarkDirty"
	MethodMarkResolved    = "Store.MarkResolved"
	MethodSaveCheckpoint  = "Checkpointer.SaveCheckpoint"
	MethodCheckpoints     = "Checkpointer.Checkpoints"
	MethodClearCheckpoint = "Checkpointer.ClearCheckpoint"
	MethodRecordRelease   = "Releaser.RecordRelease"
	MethodReleases        = "Releaser.Releases"
	MethodBeginShadow     = "Shadows.BeginShadow"
	MethodSaveShadow      = "Shadows.SaveShadow"
	MethodConfirmShadow   = "Shadows.ConfirmShadow"
	MethodShadowStates    = "Shadows.ShadowStates"
	MethodClearShadow     = "Shadows.ClearShadow"
)

// The change-stream methods, acting on one open stream handle.
const (
	MethodStreamNext        = "Stream.Next"
	MethodStreamAcknowledge = "Stream.Acknowledge"
	MethodStreamClose       = "Stream.Close"
	MethodStreamDrop        = "Stream.Drop"
)

// The callbacks the plugin sends back to the host while a request of its own is open.
const (
	MethodCatchUp = "host.CatchUp"
	MethodLog     = "host.log"
)

// The two names a store handle carries, naming the history or the seed table of one connection.
const (
	StoreHistory = "history"
	StoreSeeds   = "seeds"
)

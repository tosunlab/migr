// Package plugin is the host half of the driver plugin protocol: a driver.Driver whose every call is
// an RPC to a driver running as a subprocess.
//
// New returns a driver registered under the name "plugin". It resolves the plugin binary from
// migr.yaml's plugin and plugin_args, starts it lazily on first use in a process group of its own,
// forwards its stderr to the host, and tears the group down when the last session closes or Close is
// called. A plugin that dies mid-call fails that call with an error naming it and what to do next.
//
// The proxy is one Go type that implements every optional driver, session and history-store
// interface and answers driver.As through Declares with exactly what the plugin reported at its
// handshake and at Open, so the engine detects a plugin's optional interfaces as if it were in
// process. Everything a session answers without I/O -- its capabilities, server version, catalog and
// dialect -- is fetched once at Open and served from the proxy's memory; a capability verdict for a
// specific operation is resolved on demand and cached.
package plugin

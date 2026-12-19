// Package serve is the plugin half of the driver plugin protocol: it turns any driver.Driver
// constructor into a plugin binary.
//
// A plugin's main is one line, serve.Main(mydriver.New). From there this package reads version-1
// JSON-RPC from stdin, writes it to stdout, and routes every method docs/driver-protocol.md defines
// to the real driver, its session, its history stores, its optional interfaces and its change
// streams. It holds the opaque handles the host addresses those by, runs the real Transact as a
// parked goroutine so the host can drive a transaction statement by statement, and answers the
// host's host.CatchUp callback while a Shadower.Cutover is open.
//
// It imports only the driver contract and the value packages beneath it, plus the shared codec, so a
// generator can copy it verbatim into the public SDK.
package serve

// Command migr-driver-sqlite serves the SQLite driver to migr as a subprocess plugin.
//
// migr loads it through the `plugin` driver (migr.yaml: `driver: plugin`,
// `plugin: <path to this binary>`), speaking the protocol in docs/driver-protocol.md.
// It proves the plugin boundary: the same driver core that ships in-tree passes the driver
// and zero-downtime conformance suites unmodified when reached over a real subprocess.
package main

import (
	"log"

	"github.com/tosunlab/migr/plugins/sqlite"
	"github.com/tosunlab/migr/sdk/driver/driver/serve"
)

func main() {
	if err := serve.Main(sqlite.New); err != nil {
		log.Fatal(err)
	}
}

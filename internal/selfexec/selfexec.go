// Package selfexec gives a test binary that runs itself as a child the environment that child needs.
package selfexec

import (
	"os"
	"strings"
)

// noExitSleep stops a race-instrumented child sleeping a second before it exits, which the race runtime does by default.
const noExitSleep = "atexit_sleep_ms=0"

// Environ returns this process's environment for a re-executed copy of it, with extra appended.
func Environ(extra ...string) []string {
	env := make([]string, 0, len(os.Environ())+len(extra)+1)
	race := "GORACE=" + noExitSleep

	for _, kv := range os.Environ() {
		if options, ok := strings.CutPrefix(kv, "GORACE="); ok {
			race = strings.TrimSpace("GORACE=" + noExitSleep + " " + options)

			continue
		}

		env = append(env, kv)
	}

	return append(append(env, race), extra...)
}

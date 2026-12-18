package plugin

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/tosunlab/migr/internal/remedy"
)

// driverPathVar is the environment variable a bare plugin name is searched in before PATH.
const driverPathVar = "MIGR_DRIVER_PATH"

// stderrLines is how many of a plugin's last log lines the proxy keeps for a death report.
const stderrLines = 20

// errNoPlugin marks a database that chose driver: plugin and named no plugin, which is a config error.
var errNoPlugin = errors.New("driver: plugin needs a plugin binary, and plugin is not set")

// resolvePlugin resolves the plugin binary to an absolute path, as a path against the project dir or a bare name on the search path.
func resolvePlugin(name, dir string) (string, error) {
	path, err := locatePlugin(name, dir)
	if err != nil {
		return "", err
	}

	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolving the driver plugin path %s: %w", path, err)
	}

	return abs, nil
}

// locatePlugin finds the plugin binary without anchoring it, which resolvePlugin then makes absolute.
func locatePlugin(name, dir string) (string, error) {
	if strings.TrimSpace(name) == "" {
		return "", remedy.With(errNoPlugin, "set plugin in migr.yaml to the driver plugin's path or name")
	}

	if isPath(name) {
		return firstExecutable(anchored(name, dir))
	}

	if found := searchDriverPath(name); found != "" {
		return found, nil
	}

	if found, err := exec.LookPath(name); err == nil {
		return found, nil
	}

	return "", remedy.With(
		fmt.Errorf("the driver plugin %q is on neither %s nor PATH", name, driverPathVar),
		fmt.Sprintf("install the plugin on PATH, add its directory to %s, or set plugin to its path", driverPathVar))
}

// isPath reports whether a plugin setting is a path rather than a bare name to search for.
func isPath(name string) bool {
	return strings.ContainsRune(name, '/') || strings.ContainsRune(name, filepath.Separator)
}

// anchored resolves a relative plugin path against the project directory, and leaves an absolute one.
func anchored(path, dir string) string {
	if filepath.IsAbs(path) || dir == "" {
		return path
	}

	return filepath.Join(dir, path)
}

// searchDriverPath returns the first executable of a bare name on the driver search path, and empty for none.
func searchDriverPath(name string) string {
	for _, dir := range filepath.SplitList(os.Getenv(driverPathVar)) {
		if dir == "" {
			continue
		}

		if path, err := firstExecutable(filepath.Join(dir, name)); err == nil {
			return path
		}
	}

	return ""
}

// firstExecutable returns the first runnable file a plugin path can name, or the error the path as written gives.
func firstExecutable(path string) (string, error) {
	var first error

	for _, candidate := range driverCandidates(path) {
		found, err := validateExecutable(candidate)
		if err == nil {
			return found, nil
		}

		if first == nil {
			first = err
		}
	}

	return "", first
}

// validateExecutable reports a plugin path that is a runnable file, or a config error naming what is wrong.
func validateExecutable(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", remedy.With(fmt.Errorf("the driver plugin %s cannot be read: %w", path, err),
			"check that the plugin path in migr.yaml points at an existing file")
	}

	if info.IsDir() || !isExecutable(info) {
		return "", remedy.With(fmt.Errorf("the driver plugin %s is not an executable file", path), notExecutableHint)
	}

	return path, nil
}

// processDialer returns a dialer that starts the plugin as a subprocess in a process group of its own.
func (p *proxy) processDialer() dialFunc {
	return p.startProcess
}

// startProcess starts the plugin, wiring its three streams and forwarding its stderr to the host.
func (p *proxy) startProcess(ctx context.Context) (*transport, error) {
	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("opening the plugin's stdin: %w", err)
	}

	outR, outW, err := os.Pipe()
	if err != nil {
		return nil, errors.Join(fmt.Errorf("opening the plugin's stdout: %w", err), inR.Close(), inW.Close())
	}

	errR, errW, err := os.Pipe()
	if err != nil {
		return nil, errors.Join(fmt.Errorf("opening the plugin's stderr: %w", err),
			inR.Close(), inW.Close(), outR.Close(), outW.Close())
	}

	//nolint:gosec // G204: the plugin path is operator-configured, which is the point of a plugin driver.
	cmd := exec.CommandContext(ctx, p.path, p.opts.PluginArgs...)
	cmd.Dir = p.opts.Dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = inR, outW, errW
	setProcessGroup(cmd)
	cmd.Cancel = func() error { return killGroup(cmd) }

	if err := cmd.Start(); err != nil {
		return nil, errors.Join(p.startFailure(err), inR.Close(), inW.Close(), outR.Close(), outW.Close(), errR.Close(), errW.Close())
	}

	_ = inR.Close()
	_ = outW.Close()
	_ = errW.Close()

	go p.forwardStderr(errR)

	stop, kill := terminator(cmd, inW, outR, errR)

	return &transport{reader: outR, writer: inW, stop: stop, kill: kill}, nil
}

// startFailure reports a plugin that would not start at all, naming it and what to do.
func (p *proxy) startFailure(cause error) error {
	return remedy.With(fmt.Errorf("the driver plugin at %s could not be started: %w", p.path, cause),
		"check that the plugin path in migr.yaml is a runnable binary for this platform")
}

// terminator returns a graceful stop and a force kill over the plugin, sharing one reap so either ends it once.
func terminator(cmd *exec.Cmd, inW, outR, errR *os.File) (stop, kill func() error) {
	var once sync.Once

	var result error

	run := func(force bool) error {
		once.Do(func() {
			if force {
				_ = killGroup(cmd)
			} else {
				_ = inW.Close()
			}

			result = awaitExit(cmd)

			_ = outR.Close()
			_ = errR.Close()
		})

		return ignoreKill(result)
	}

	return func() error { return run(false) }, func() error { return run(true) }
}

// awaitExit waits the shutdown grace for the plugin to exit on its own, then kills its process group.
func awaitExit(cmd *exec.Cmd) error {
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	timer := time.NewTimer(shutdownGrace)
	defer timer.Stop()

	select {
	case err := <-done:
		return err
	case <-timer.C:
		_ = killGroup(cmd)

		return <-done
	}
}

// ignoreKill drops the exit error a killed process reports, which is the stop working as intended.
func ignoreKill(err error) error {
	if err == nil {
		return nil
	}

	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return nil
	}

	return err
}

// forwardStderr copies a plugin's stderr to the host's logger, keeping the last lines for a death report.
func (p *proxy) forwardStderr(r io.Reader) {
	reader := bufio.NewReader(r)

	for {
		line, err := reader.ReadString('\n')

		if trimmed := strings.TrimRight(line, "\r\n"); trimmed != "" {
			p.logStderr(trimmed)
		}

		if err != nil {
			return
		}
	}
}

// logStderr records one of a plugin's stderr lines, keeping it for a death report and logging it.
func (p *proxy) logStderr(line string) {
	p.stderr.add(line)
	p.logger().Info(line, "plugin", p.Name())
}

// ring keeps the last few lines a plugin wrote, so a death report can quote them.
type ring struct {
	mu    sync.Mutex
	lines []string
}

// newRing returns an empty ring.
func newRing() *ring {
	return &ring{}
}

// add records one line, dropping the oldest once the ring is full.
func (r *ring) add(line string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.lines = append(r.lines, line)
	if len(r.lines) > stderrLines {
		r.lines = r.lines[len(r.lines)-stderrLines:]
	}
}

// tail returns the kept lines joined, and empty where the plugin wrote none.
func (r *ring) tail() string {
	r.mu.Lock()
	defer r.mu.Unlock()

	return strings.Join(r.lines, "; ")
}

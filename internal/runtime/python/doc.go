// Package python is the runtime adapter for migrations written in Python.
//
// It finds a Python interpreter, asks it what it is and whether this project's migr package
// is importable, and hands back `<interpreter> -m migr`. Starting it is not this package's: an
// adapter returns a Command description and internal/runtime.Session owns the pipes, the
// process group, §8.2's timers and the kill.
//
// # Which interpreter
//
// A project's own, by preference: Command runs <root>/.venv/bin/python (on Windows
// .venv\Scripts\python.exe) when the project has one, since that is where pip install migr
// put the package, and only python3 on PATH (python on Windows) when it does not. Discover
// has no project to look in, so it answers the narrower question -- is there any Python on
// PATH at all -- which a report may ask without paying for a probe.
//
// # What one probe answers
//
// Command runs the interpreter once, with the project root as its working directory, and
// reads three facts off one marked line: the version it reports, the directory its migr
// package was imported from, and that package's own VERSION. The line is marked, and any
// stdout that is more than that one line is refused: a printing sitecustomize, usercustomize
// or .pth runs at interpreter startup, so whatever it prints would reach the runtime's
// protocol stream ahead of the initialize result, where the engine cannot frame it --
// refusing it in the probe is what keeps it out of a run, since the probe is the same
// interpreter. PYTHONSTARTUP is not among the causes: it does not run under -c or -m. The
// probe cannot raise -- it catches the import -- so one process answers every question and
// this package decides which failure to report: the version first, since a Python old enough
// to matter may not import a package written for a newer one, and would otherwise be reported
// as a missing install.
//
// # What this adapter deliberately does not do
//
// There is no build, no stamp, no cache and no .migr/ directory. Python loads its own source,
// so there is nothing to generate and nothing whose staleness needs deciding. It also leaves
// the environment alone, which is §9's rule: a project's own PYTHONPATH or VIRTUAL_ENV is the
// operator's, and clearing it to defend the protocol stream would break a legitimate layout.
//
// The resulting Command carries the arguments -B -m migr, where the Go adapter's carries none.
// That is not in tension with docs/protocol.md §9: what §9 forbids is a runtime depending on
// argv, and migr-runtime-python reads none -- -B is consumed by the interpreter and never reaches
// sys.argv. Naming the module to the interpreter is how the program is spelled, and -B is there so
// importing each migration writes no __pycache__ into the migrations directory, which the engine's
// own flat, strict discovery (internal/migration) would otherwise refuse as a stray directory.
//
// # Where the cross-language proof lives
//
// Here, in conformance_test.go, behind //go:build conformance: depguard permits only cmd/migr
// to name a concrete runtime, so the suite in test/conformance/runtime cannot start one and
// each adapter carries its own run. It builds a project around a .venv whose site-packages
// points at sdk/python/src, writes the fixture set into it, and holds every operation the
// runtime emits to a file that belongs to no language. The tag is there because Python with
// the SDK on its path is a toolchain make test may not have, and under the tag a missing one
// is a failure rather than a skip: asking for that run is a statement that it is present.
package python

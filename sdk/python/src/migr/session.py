"""One conversation with an engine: the two streams, and everything in flight on them.

There is one read loop, and that is what keeps $/cancel readable while work is running. A session that
served migration.execute inline would leave the notification sitting behind the very work it was sent
to stop, so the two long methods are dispatched to a worker thread of their own and answered when they
finish, while the read loop keeps delivering responses and handling cancels.

There are two tables and never one. pending is this side's own callbacks, keyed by this side's own
sequence; running is the engine's requests this side is working on, each with its own Signal.
docs/protocol.md section 2.5 is explicit that an id is unique only within its own direction.

The runtime holds none of section 8.2's timers. Every one of them is a timer the engine keeps and a
kill the engine performs, and migration.execute deliberately has none at all -- a backfill over a large
table legitimately runs for hours.
"""

from __future__ import annotations

import os
import sys
import threading
import time
import traceback
from typing import Any, Callable, Iterable

from .load import Declared, Loaded, Registry
from .migration import check, dependencies, online, phase, replaces, undone
from .schema import Call, Host, new_schema
from .version import LANGUAGE, SDK_NAME, VERSION, language_runtime
from .wire.code import (
    CANCELED,
    DECLARED_IRREVERSIBLE,
    INTERNAL_ERROR,
    METHOD_NOT_FOUND,
    MIGRATION_FAILED,
    NO_DOWN_AUTHORED,
    SESSION_STATE,
    UNKNOWN_MIGRATION,
    UNSUPPORTED_IR,
    UNSUPPORTED_PROTOCOL,
    ProtocolError,
)
from .wire.frame import new_reader, new_writer, refuse
from .wire.message import (
    failure,
    is_notification,
    is_response,
    notification,
    request,
    response,
)
from .wire.method import (
    CANCEL,
    INITIALIZE,
    IR_VERSION,
    MIGRATION_DISCOVER,
    MIGRATION_EXECUTE,
    MIGRATION_VALIDATE,
    PROTOCOL_VERSION,
    SCHEMA_DECLARE,
    SHUTDOWN,
)
from .wire.payload import read_cancel, read_execute, read_initialize, read_validate

_SHUTDOWN_GRACE = 2.0
"""_SHUTDOWN_GRACE bounds how long a lost engine waits on worker threads before exiting (protocol section 9)."""


EXIT_OK = 0
"""EXIT_OK is what a runtime exits with after answering shutdown, and after losing its engine."""

EXIT_FAILED = 1
"""EXIT_FAILED is what a runtime exits with when the channel broke under it."""

DECLARE_SUBJECT = "schema"
"""DECLARE_SUBJECT is what a declared schema's recording is keyed by, since it names no migration."""


class Aborted(Exception):
    """Aborted is raised by a callback whose request the engine has abandoned."""


class Signal:
    """Signal is aborted when the engine abandons a request, which every callback refuses after."""

    def __init__(self) -> None:
        self._event = threading.Event()

    @property
    def aborted(self) -> bool:
        """aborted reports whether the request this signal belongs to has been abandoned."""
        return self._event.is_set()

    def abort(self) -> None:
        """abort marks the request abandoned, which wakes anything waiting on this signal."""
        self._event.set()

    def throw_if_aborted(self) -> None:
        """throw_if_aborted raises Aborted when the request has already been abandoned."""
        if self._event.is_set():
            raise Aborted()

    def wait(self, timeout: float | None = None) -> bool:
        """wait blocks until this signal is aborted, which a migration may do to await cancellation."""
        return self._event.wait(timeout)


class _Slot:
    """_Slot is where one in-flight callback's answer is left for the thread waiting on it."""

    def __init__(self) -> None:
        self.message: dict[str, Any] | None = None


def run(
    load: Callable[[Any], Registry],
    input: Iterable[bytes] | None = None,
    send: Callable[[str], None] | None = None,
) -> int:
    """run serves this program as a migr runtime until the engine is done with it."""
    sender = send if send is not None else guard()
    source = input if input is not None else _stdin_chunks()

    return _serve(load, source, sender)


def guard() -> Callable[[str], None]:
    """guard moves fd 1 to stderr so a child process inherits it, keeping a duplicate for the protocol."""
    protocol_fd = os.dup(1)
    os.dup2(2, 1)
    sys.stdout = sys.stderr

    def send(line: str) -> None:
        os.write(protocol_fd, line.encode("utf-8"))

    return send


def _stdin_chunks() -> Iterable[bytes]:
    """_stdin_chunks reads this process's own stdin in blocks, which is what a pipe delivers."""
    fd = sys.stdin.fileno()

    while True:
        chunk = os.read(fd, 1 << 16)

        if not chunk:
            return

        yield chunk


def _serve(
    load: Callable[[Any], Registry],
    source: Iterable[bytes],
    send: Callable[[str], None],
) -> int:
    reader = new_reader(source)
    writer = new_writer(send)
    cond = threading.Condition()
    pending: dict[int, _Slot] = {}
    running: dict[int, Signal] = {}
    workers: list[threading.Thread] = []

    box: dict[str, Any] = {
        "state": "new",
        "project": None,
        "sequence": 0,
        "load_done": False,
        "registry": None,
        "load_error": None,
    }
    load_lock = threading.Lock()

    def answer(m: dict[str, Any]) -> None:
        writer.write(m)

    def callback(method: str, params: Any, signal: Signal) -> Any:
        signal.throw_if_aborted()

        with cond:
            box["sequence"] += 1
            id = box["sequence"]
            slot = _Slot()
            pending[id] = slot

        try:
            writer.write(request(id, method, params))

            with cond:
                while slot.message is None and not signal.aborted:
                    cond.wait()

                held = slot.message
        finally:
            with cond:
                pending.pop(id, None)

        if held is None:
            raise _canceled(method)

        return _payload(held)

    host: Host = _Callbacks(callback, lambda method, params: _notify(writer, method, params))

    def deliver(m: dict[str, Any]) -> None:
        id = m.get("id")

        with cond:
            slot = pending.get(id) if isinstance(id, int) else None

            if slot is not None:
                slot.message = m
                cond.notify_all()

    def notified(m: dict[str, Any]) -> None:
        if m.get("method") != CANCEL:
            return

        named = read_cancel(m.get("params"))

        with cond:
            signal = running.get(named.id if named is not None else -1)

            if signal is not None:
                signal.abort()

            cond.notify_all()

    def migrations() -> Registry:
        if box["project"] is None:
            raise ProtocolError(INTERNAL_ERROR, "no project was opened by the handshake")

        with load_lock:
            if not box["load_done"]:
                try:
                    box["registry"] = load(box["project"])
                except Exception as thrown:  # noqa: BLE001 - reported on every call, not raised once
                    box["load_error"] = thrown

                box["load_done"] = True

        if box["load_error"] is not None:
            raise _unloadable(box["load_error"])

        return box["registry"]

    def initialize(id: int, params: Any) -> dict[str, Any]:
        offered = read_initialize(params)

        if PROTOCOL_VERSION not in offered.protocol_versions:
            raise ProtocolError(
                UNSUPPORTED_PROTOCOL,
                f"this SDK speaks protocol version {PROTOCOL_VERSION}; the engine offered "
                + ", ".join(str(v) for v in offered.protocol_versions),
                {"supported": [PROTOCOL_VERSION]},
            )

        if offered.ir_version < 1:
            raise ProtocolError(
                UNSUPPORTED_IR,
                f"the engine stated IR version {offered.ir_version}, and no version below 1 exists",
            )

        box["project"] = offered
        box["state"] = "ready"

        return response(
            id,
            {
                "protocolVersion": PROTOCOL_VERSION,
                "runtime": {"name": LANGUAGE, "version": language_runtime()},
                "sdk": {"name": SDK_NAME, "version": VERSION},
            },
        )

    def discover(id: int) -> dict[str, Any]:
        registry = migrations()

        return response(id, {"migrations": _listed(registry)})

    def ir_version() -> int:
        project = box["project"]

        return project.ir_version if project is not None else IR_VERSION

    def execute(params: Any, signal: Signal) -> dict[str, Any]:
        asked = read_execute(params)
        entry = found(asked.id)
        window = new_schema(
            Call(
                migration=asked.id,
                direction=asked.direction,
                mode=asked.mode,
                signal=signal,
                ir_version=ir_version(),
            ),
            host,
        )

        return {"operations": _performed(_chosen(entry, asked.direction), window)}

    def declare_schema(signal: Signal) -> dict[str, Any]:
        registry = migrations()
        window = new_schema(
            Call(
                migration=DECLARE_SUBJECT,
                direction="up",
                mode="plan",
                signal=signal,
                ir_version=ir_version(),
            ),
            host,
        )

        return {"operations": _declared_through(registry.declarations(), window)}

    def validate(params: Any) -> dict[str, Any]:
        entry = found(read_validate(params).id)

        try:
            check(entry.migration)
        except BaseException as thrown:  # noqa: BLE001 - any user failure becomes the migration's own
            _trace(thrown)
            raise ProtocolError(MIGRATION_FAILED, f"{entry.file}: {_describe(thrown)}") from thrown

        return {}

    def found(version: str) -> Loaded:
        entry = migrations().lookup(version)

        if entry is None:
            raise ProtocolError(
                UNKNOWN_MIGRATION, f"no migration is registered under that version: {version}"
            )

        return entry

    def handled(method: str, params: Any, signal: Signal) -> Any:
        if method == MIGRATION_VALIDATE:
            return validate(params)

        if method == SCHEMA_DECLARE:
            return declare_schema(signal)

        return execute(params, signal)

    def perform(id: int, method: str, params: Any, signal: Signal) -> dict[str, Any]:
        try:
            result = handled(method, params, signal)

            return failure(id, _canceled(method)) if signal.aborted else response(id, result)
        except BaseException as thrown:  # noqa: BLE001 - every failure, SystemExit included, becomes an answer
            return failure(id, _canceled(method) if signal.aborted else _failed(thrown))

    def background(id: int, method: str, params: Any) -> None:
        controller = Signal()

        with cond:
            running[id] = controller

        def task() -> None:
            try:
                _answered(answer, id, perform(id, method, params, controller))
            finally:
                with cond:
                    running.pop(id, None)

        worker = threading.Thread(target=task, daemon=True)
        workers.append(worker)
        worker.start()

    def admit(method: str) -> None:
        if box["state"] == "new" and method != INITIALIZE:
            raise ProtocolError(
                SESSION_STATE,
                f'"{method}" arrived before initialize, '
                "which is the first message on the channel",
            )

        if box["state"] == "ready" and method == INITIALIZE:
            raise ProtocolError(
                SESSION_STATE, "initialize arrived twice, and this session is already open"
            )

    def served(id: int, method: str, params: Any) -> None:
        if method in (MIGRATION_EXECUTE, MIGRATION_VALIDATE, SCHEMA_DECLARE):
            background(id, method, params)

            return

        try:
            answer(initialize(id, params) if method == INITIALIZE else discover(id))
        except Exception as thrown:  # noqa: BLE001 - becomes this request's failure
            answer(failure(id, _failed(thrown)))

    def dispatch(m: dict[str, Any]) -> bool:
        id = m["id"]
        method = m["method"]

        try:
            admit(method)
        except Exception as thrown:  # noqa: BLE001 - becomes this request's failure
            answer(failure(id, _failed(thrown)))

            return False

        if method == SHUTDOWN:
            answer(response(id, {}))

            return True

        served(id, method, m.get("params"))

        return False

    def route(m: dict[str, Any]) -> bool:
        if is_response(m):
            deliver(m)

            return False

        if is_notification(m):
            notified(m)

            return False

        if not _knows(m["method"]):
            answer(
                failure(
                    m["id"],
                    ProtocolError(
                        METHOD_NOT_FOUND,
                        f'"{m["method"]}" is not a method this runtime serves',
                    ),
                )
            )

            return False

        return dispatch(m)

    def ended(thrown: BaseException) -> int:
        refusal = refuse(thrown)

        if refusal is not None:
            try:
                writer.write(refusal)
            except Exception:  # noqa: BLE001 - nothing more can be told to a broken channel
                pass

        return EXIT_FAILED

    def loop() -> int:
        while True:
            try:
                m = reader.read()
            except BaseException as thrown:  # noqa: BLE001 - a framing failure ends the session
                return ended(thrown)

            if m is None:
                return EXIT_OK

            if route(m):
                return EXIT_OK

    def _listed(registry: Registry) -> list[dict[str, Any]]:
        try:
            return [_discovered(entry) for entry in registry.all()]
        except Exception as thrown:  # noqa: BLE001 - every problem with the directory at once
            raise _unloadable(thrown) from thrown

    code = loop()

    with cond:
        for controller in list(running.values()):
            controller.abort()

        cond.notify_all()

    deadline = time.monotonic() + _SHUTDOWN_GRACE

    for worker in workers:
        remaining = deadline - time.monotonic()

        if remaining <= 0:
            break

        worker.join(timeout=remaining)

    return code


class _Callbacks:
    """_Callbacks is the Host the window calls through, bound to this session's numbering and streams."""

    def __init__(
        self,
        call: Callable[[str, Any, Signal], Any],
        notify: Callable[[str, Any], None],
    ) -> None:
        self._call = call
        self._notify = notify

    def call(self, method: str, params: Any, signal: Signal) -> Any:
        """call sends one request and waits for its answer, which the signal abandons."""
        return self._call(method, params, signal)

    def notify(self, method: str, params: Any) -> None:
        """notify sends one notification, which nothing answers and nothing waits on."""
        self._notify(method, params)


def _notify(writer: Any, method: str, params: Any) -> None:
    """_notify writes one notification, swallowing a broken channel the read loop will also find."""
    try:
        writer.write(notification(method, params))
    except Exception:  # noqa: BLE001 - the read loop reports the broken channel
        pass


def _discovered(entry: Loaded) -> dict[str, Any]:
    """_discovered renders one loaded migration as migration.discover carries it."""
    out: dict[str, Any] = {
        "version": entry.version,
        "file": entry.file,
        "dependencies": list(dependencies(entry.migration)),
    }

    declared_phase = phase(entry.migration)

    if declared_phase is not None:
        wire: dict[str, Any] = {"change": declared_phase.change, "name": declared_phase.name}

        if declared_phase.after not in (None, ""):
            wire["after"] = declared_phase.after

        out["phase"] = wire

    declared_online = online(entry.migration)

    if declared_online is not None:
        out["online"] = declared_online

    declared_replaces = replaces(entry.migration)

    if declared_replaces:
        out["replaces"] = list(declared_replaces)

    return out


def _declared_through(declarations: list[Declared], window: Any) -> int:
    """_declared_through runs every declaration through one window, in order, then seals it."""
    raised_by: BaseException | None = None

    try:
        for declared in declarations:
            declared.declare(window)
    except Exception as thrown:  # noqa: BLE001 - surfaced after the window is sealed
        raised_by = thrown

    emitted = 0

    try:
        emitted = window.seal()
    except Exception as thrown:  # noqa: BLE001 - the first failure wins
        if raised_by is None:
            raised_by = thrown

    if raised_by is not None:
        raise raised_by

    return emitted


def _performed(direction: Callable[[Any], None], window: Any) -> int:
    """_performed runs one direction of a migration, then seals the window it acted through."""
    raised_by: BaseException | None = None

    try:
        direction(window)
    except Exception as thrown:  # noqa: BLE001 - surfaced after the window is sealed
        raised_by = thrown

    emitted = 0

    try:
        emitted = window.seal()
    except Exception as thrown:  # noqa: BLE001 - the first failure wins
        if raised_by is None:
            raised_by = thrown

    if raised_by is not None:
        raise raised_by

    return emitted


def _chosen(entry: Loaded, direction: str) -> Callable[[Any], None]:
    """_chosen returns what runs a migration one way, or section 7.4's refusal for a down it lacks."""
    m = entry.migration

    if direction == "up":
        return lambda s: m.up(s)

    answer = undone(m)

    if answer.undo == "declared":
        raise ProtocolError(
            DECLARED_IRREVERSIBLE,
            "this migration declares that it cannot be undone",
            {"reason": answer.reason},
        )

    down = m.down

    if answer.undo == "derived" or down is None:
        raise ProtocolError(NO_DOWN_AUTHORED, f"{entry.file} authors no down of its own")

    return lambda s: down(s)


def _knows(method: str) -> bool:
    """_knows reports whether a method is one this protocol version defines for a runtime to serve."""
    return method in (
        INITIALIZE,
        MIGRATION_DISCOVER,
        MIGRATION_EXECUTE,
        MIGRATION_VALIDATE,
        SCHEMA_DECLARE,
        SHUTDOWN,
    )


def _canceled(method: str) -> ProtocolError:
    """_canceled is what a request abandoned because the other side asked is answered with."""
    return ProtocolError(CANCELED, f"{method} was abandoned because the engine asked")


def _failed(thrown: BaseException) -> ProtocolError:
    """_failed renders whatever a handler raised as the error its response carries, logging its trace."""
    if isinstance(thrown, ProtocolError):
        return thrown

    _trace(thrown)

    return ProtocolError(MIGRATION_FAILED, _describe(thrown))


def _trace(thrown: BaseException) -> None:
    """_trace writes one failure's traceback to stderr, which is the stream the engine logs."""
    traceback.print_exception(type(thrown), thrown, thrown.__traceback__, file=sys.stderr)


def _answered(write: Callable[[dict[str, Any]], None], id: int, message: dict[str, Any]) -> None:
    """_answered writes one answer, falling back to a renderable failure when the answer will not encode."""
    try:
        write(message)

        return
    except Exception:  # noqa: BLE001 - a broken channel is the read loop's to report
        pass

    try:
        write(_fallback(id, message))
    except Exception:  # noqa: BLE001 - nothing more can be told to a broken channel
        pass


def _fallback(id: int, message: dict[str, Any]) -> dict[str, Any]:
    """_fallback rebuilds a failure whose message is pure ASCII, for one whose own would not encode."""
    error = message.get("error") if isinstance(message, dict) else None
    code = error.get("code") if isinstance(error, dict) else MIGRATION_FAILED
    raw = error.get("message", "") if isinstance(error, dict) else ""
    safe = raw.encode("utf-8", "backslashreplace").decode("ascii", "replace")

    return failure(
        id,
        ProtocolError(
            code if isinstance(code, int) else MIGRATION_FAILED,
            safe or "the answer could not be encoded",
        ),
    )


def _payload(m: dict[str, Any]) -> Any:
    """_payload reads the result one answer carries, or raises the error it carries instead."""
    error = m.get("error")

    if error is not None:
        return _raised(error.get("code"), error.get("message"), error.get("data"))

    return m.get("result")


def _raised(code: int, message: str, data: Any) -> Any:
    """_raised turns an error the host answered with into one a migration can branch on."""
    raise ProtocolError(code, message, data if isinstance(data, dict) else None)


def _unloadable(thrown: BaseException) -> ProtocolError:
    """_unloadable reports migrations that could not be read, with the code discover uses."""
    return thrown if isinstance(thrown, ProtocolError) else ProtocolError(
        INTERNAL_ERROR, _describe(thrown)
    )


def _describe(thrown: BaseException) -> str:
    """_describe names what was thrown, prefixing its type so a blank or bare value still reads."""
    text = str(thrown)
    name = type(thrown).__name__

    return f"{name}: {text}" if text else name

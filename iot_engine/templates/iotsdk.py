"""SDK for extending the IoT agent from Python.

Write a driver for a new protocol, or a simulator for a device, as a small
program. The agent starts the program and talks to it over standard input
and output, one JSON message per line; this module hides that.

    import iotsdk

    class Conn(iotsdk.Conn):
        def execute(self, call):
            if call["kind"] == "Say":
                return call["spec"]["text"]
            raise iotsdk.CallError("unknown kind " + call["kind"])

    class Echo(iotsdk.Driver):
        protocol = "echo"
        kinds = [iotsdk.Kind("Say", spec={"required": ["text"]})]
        def open(self, device):
            return Conn()

    if __name__ == "__main__":
        iotsdk.serve(Echo())

Anything the program prints to standard error ends up in the agent's log.
Standard output belongs to the SDK: use log() instead of print().

Needs only the Python standard library (3.8 or newer).
"""

import json
import sys
import threading

PROTOCOL_VERSION = 1

__all__ = [
    "Driver", "Conn", "Kind", "DeviceError", "DeviceTimeout", "CallError", "NotFound",
    "serve", "serve_simulator", "log",
]


class DriverError(Exception):
    """Base of the errors the agent understands. Any other exception is
    reported as an internal error (HTTP 500)."""
    kind = "internal"
    timeout = False


class DeviceError(DriverError):
    """The device is unreachable or answered with a failure (502)."""
    kind = "device"


class DeviceTimeout(DeviceError):
    """The device did not answer in time (504)."""
    timeout = True


class CallError(DriverError):
    """The call cannot be carried out as asked (422)."""
    kind = "call"


class NotFound(DriverError):
    """The thing addressed does not exist (404)."""
    kind = "notFound"


class Kind:
    """One operation a driver offers.

    spec is the JSON Schema of the kind's spec ("properties", "required",
    ...). The agent validates every workload against it before the driver
    sees it. stream=True marks a kind that delivers messages over time
    (Conn.subscribe) instead of answering once (Conn.execute).
    """

    def __init__(self, name, description="", spec=None, stream=False):
        self.name, self.description, self.spec, self.stream = name, description, spec, stream

    def to_wire(self):
        wire = {"name": self.name}
        if self.description:
            wire["description"] = self.description
        if self.spec is not None:
            wire["spec"] = self.spec
        if self.stream:
            wire["stream"] = True
        return wire


class Conn:
    """The session with one device. The agent never runs two execute calls
    on the same Conn at once."""

    def execute(self, call):
        """Carry out call (a dict with kind, spec, method, params, data) and
        return something JSON can carry."""
        raise CallError("this driver cannot execute " + call.get("kind", ""))

    def subscribe(self, call, deliver, stopped):
        """Hand every incoming message (a dict) to deliver until stopped (a
        threading.Event) is set. May run at the same time as execute."""
        raise CallError("this driver has no stream kinds")

    def close(self):
        pass


class Driver:
    """Implement open, and set protocol and kinds."""
    protocol = ""
    kinds = []

    def open(self, device):
        """Check the device's settings (a dict with name, labels, protocol,
        address, options) and return its Conn. Do not touch the network
        here: connect on first use, so that an offline device does not stop
        the agent from starting."""
        raise NotImplementedError


def log(*parts):
    """Write a line to the agent's log."""
    print(*parts, file=sys.stderr, flush=True)


class _Server:
    def __init__(self, driver, out):
        self.driver, self.out = driver, out
        self.write_lock, self.lock = threading.Lock(), threading.Lock()
        self.conns, self.streams, self.next_conn = {}, {}, 0

    def send(self, message):
        line = json.dumps(message, separators=(",", ":"), default=str)
        with self.write_lock:
            self.out.write(line + "\n")
            self.out.flush()

    def reply(self, request_id, result=None, error=None):
        if error is None:
            self.send({"id": request_id, "result": result if result is not None else {}})
            return
        wire = {"kind": "internal", "message": str(error) or type(error).__name__}
        if isinstance(error, DriverError):
            wire["kind"] = error.kind
            if error.timeout:
                wire["timeout"] = True
        self.send({"id": request_id, "error": wire})

    def conn(self, handle):
        with self.lock:
            if handle not in self.conns:
                raise RuntimeError("no open connection %s" % handle)
            return self.conns[handle]

    def handle(self, message):
        request_id, method, params = message.get("id", 0), message.get("method"), message.get("params") or {}
        try:
            if method == "describe":
                self.reply(request_id, {
                    "protocolVersion": PROTOCOL_VERSION, "protocol": self.driver.protocol,
                    "kinds": [kind.to_wire() for kind in self.driver.kinds]})
            elif method == "open":
                conn = self.driver.open(params.get("device") or {})
                with self.lock:
                    self.next_conn += 1
                    handle = self.next_conn
                    self.conns[handle] = conn
                self.reply(request_id, {"conn": handle})
            elif method == "execute":
                output = self.conn(params["conn"]).execute(params.get("call") or {})
                self.reply(request_id, {"output": output})
            elif method == "subscribe":
                self.subscribe(request_id, params)
            elif method == "unsubscribe":
                with self.lock:
                    stopped = self.streams.get(params.get("stream"))
                if stopped is not None:
                    stopped.set()
                self.reply(request_id)
            elif method == "close":
                with self.lock:
                    conn = self.conns.pop(params.get("conn"), None)
                if conn is not None:
                    conn.close()
                self.reply(request_id)
            else:
                self.reply(request_id, error=RuntimeError("unknown method %r" % method))
        except Exception as problem:  # a failing call must not stop the others
            self.reply(request_id, error=problem)

    def subscribe(self, request_id, params):
        conn, stream = self.conn(params["conn"]), params["stream"]
        stopped = threading.Event()
        with self.lock:
            self.streams[stream] = stopped
        self.reply(request_id)
        ended = {"stream": stream}
        try:
            conn.subscribe(params.get("call") or {},
                           lambda payload: self.send({"method": "message", "params": {"stream": stream, "message": payload}}),
                           stopped)
        except Exception as problem:
            wire = {"kind": "internal", "message": str(problem) or type(problem).__name__}
            if isinstance(problem, DriverError):
                wire["kind"] = problem.kind
            ended["error"] = wire
        with self.lock:
            self.streams.pop(stream, None)
        self.send({"method": "streamEnded", "params": ended})

    def shutdown(self):
        with self.lock:
            for stopped in self.streams.values():
                stopped.set()
            conns, self.conns = list(self.conns.values()), {}
        for conn in conns:
            try:
                conn.close()
            except Exception:
                pass


def serve(driver, source=None, out=None):
    """Run the driver until the agent closes the connection. Call it from
    the program's main."""
    source = source or sys.stdin
    server = _Server(driver, out or sys.stdout)
    for line in source:
        line = line.strip()
        if not line:
            continue
        try:
            message = json.loads(line)
        except ValueError:
            continue
        if message.get("method"):
            threading.Thread(target=server.handle, args=(message,), daemon=True).start()
    server.shutdown()


def serve_simulator(start, source=None, out=None):
    """Run a simulator program.

    start(request, stopped) receives the request (a dict with "listen" and
    "config") and a threading.Event; it starts serving in the background,
    returns the address it listens on, and stops when the event is set.
    """
    source, out = source or sys.stdin, out or sys.stdout
    stopped = threading.Event()
    try:
        request = json.loads(source.readline())
        reply = {"address": start(request, stopped)}
    except Exception as problem:
        reply = {"error": str(problem) or type(problem).__name__}
    out.write(json.dumps(reply) + "\n")
    out.flush()
    if "error" in reply:
        sys.exit(1)
    for _ in source:  # run until the agent closes our input
        pass
    stopped.set()

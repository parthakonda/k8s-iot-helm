# Extending the suite

There are three things to build, and a command that writes a working
starting point for each:

| You want to support... | Build a... | Start with |
|---|---|---|
| a device that speaks a protocol the agent already has | **device package**: manifests only, no code | `iot_engine new device <name>` |
| a new protocol | **driver**: a small program, in Go or Python | `iot_engine new driver <name>` |
| a device nobody has on their desk | **simulator**: manifests, or a small program | `iot_engine new simulator <name>` |

Everything `new` generates works as generated - build it, install it, call
it - so you change a running thing instead of starting from a blank file.

## A device package

```bash
iot_engine new device thermo
```

```
thermo/
  package.yaml
  simulators/thermo.yaml     a stand-in for the device
  devices/thermo.yaml        the Device, pointing at the simulator
  workloads/identify.yaml    what the device can do
  workloads/read.yaml
  services/thermo.json       the routes
```

Try it:

```bash
iot_engine package build -o /tmp/packages thermo
```

Then put the folders into a manifest folder (or publish the archive to a
store and `store install` it) and run the agent:

```bash
curl http://localhost:8790/thermo/read
```

Edit the manifests to describe the real device ([manifests.md](manifests.md),
[protocols.md](protocols.md)). Keep the simulator: it lets others try your
package, and it is what your package's users see first.

## A driver

A driver is a separate program. The agent starts it and talks to it over
its standard input and output; the SDK hides that. A driver that crashes is
restarted and takes nothing else down.

### Go

```bash
iot_engine new driver -sdk /path/to/sdk/go widget
```

`-sdk` points the new module at a local copy of the SDK. Without it the
module asks for `github.com/parthakonda/k8s-iot-helm/sdk/go` from the
network.

```bash
cd widget-driver && go build -o widget-driver .
```

The whole contract is two interfaces:

```go
type Driver interface {
    Describe() Description               // the protocol's name and its kinds
    Open(device Device) (Conn, error)    // check settings; do not connect yet
}

type Conn interface {
    Execute(ctx context.Context, call Call) (interface{}, error)
    Close() error
}
```

and `func main() { iotsdk.Serve(driver{}) }`.

- **Kinds and schemas.** `Describe` lists your kinds, each with the JSON
  Schema of its spec. The agent validates every workload against it before
  your driver sees it, and rejects manifests that use a kind you do not
  offer, at startup.
- **Settings.** `iotsdk.Read(device.Options)` reads typed values, collects
  every problem, and reports names nobody asked for - so a typo in a
  manifest stops the agent with a clear message:

  ```go
  options := iotsdk.Read(device.Options)
  timeout := options.Duration("timeout", 5*time.Second)
  unit := options.Int("unit", 1, 0, 255)
  if err := options.Err(); err != nil {
      return nil, err
  }
  ```

  Use the same on `call.Spec`, ending with `CallErr()`.
- **Connect lazily.** `Open` must not touch the network. Connect on the
  first `Execute`, and reconnect after a failure, so that an offline device
  does not stop the agent from starting.
- **One call at a time.** The agent never runs two `Execute` calls on the
  same `Conn` at once.
- **Errors decide the HTTP status:**

  | Return | The caller sees |
  |---|---|
  | `iotsdk.DeviceError(err)` | 502 - the device is unreachable or failed |
  | `iotsdk.DeviceTimeout(err)` | 504 - it did not answer in time |
  | `iotsdk.CallErrorf(...)` | 422 - the call cannot be done as asked |
  | `iotsdk.NotFoundf(...)` | 404 - the thing addressed does not exist |
  | any other error | 500 |

- **Streams.** For data the device pushes, mark a kind `Stream: true` and
  implement `Subscriber` on your `Conn`:

  ```go
  func (c *conn) Subscribe(ctx context.Context, call iotsdk.Call, deliver func(map[string]interface{})) error
  ```

  Deliver each message until `ctx` is done; return an error if the stream
  breaks, and the agent subscribes again after a pause. `Subscribe` can run
  at the same time as `Execute`. Stream kinds trigger Jobs.
- **Logging.** Anything written to standard error appears in the agent's
  log. Standard output belongs to the SDK.
- **Secrets.** A driver gets a minimal environment, not the agent's. What a
  device needs arrives in its options, which manifests fill from Secrets.

The plugins in this repository are complete examples: `plugins/websocket`
(the shortest, with a stream), `plugins/mqtt`, `plugins/snmp`.

### Python

```bash
iot_engine new driver -lang python gadget
```

```python
import iotsdk

class Conn(iotsdk.Conn):
    def execute(self, call):
        ...                              # call["kind"], call["spec"]

class Driver(iotsdk.Driver):
    protocol = "gadget"
    kinds = [iotsdk.Kind("Read", spec={"required": ["key"]})]
    def open(self, device):
        return Conn()

iotsdk.serve(Driver())
```

Raise `iotsdk.DeviceError`, `DeviceTimeout`, `CallError` or `NotFound` for
the statuses above. For a stream kind, implement
`Conn.subscribe(call, deliver, stopped)`. The SDK is one file,
`iotsdk.py`, with no dependencies; `new` puts a copy next to your driver.

### Another language

The wire format is JSON lines and is specified in
[`sdk/PROTOCOL.md`](../sdk/PROTOCOL.md). It is about 200 lines to implement.

### Installing and publishing

A driver folder is a package. During development, put it into the agent's
drivers folder (`installed/drivers`, or whatever `-plugins` names) and
restart the agent. To share it:

```bash
iot_engine package build widget-driver
```

and publish the archive to a store ([store.md](store.md)). For a compiled
driver set `platform` in `package.yaml` and build one archive per platform.

## A simulator

Most simulators need no code: the `modbus`, `telnet` / `scpi` / `line` and
`http` simulators are configured in a Simulator manifest
([manifests.md](manifests.md#simulators)).

When the device's behaviour does not fit those, write a simulator program:

```bash
iot_engine new simulator -sdk /path/to/sdk/go widget
```

```go
func start(ctx context.Context, request iotsdk.SimulatorRequest) (address string, err error) {
    // listen on request.Listen, serve in a goroutine using request.Config,
    // stop when ctx is done, and return the address you listen on
}

func main() { iotsdk.ServeSimulator(start) }
```

Installed in the drivers folder, the package's `protocols` become available
to Simulator manifests:

```yaml
kind: Simulator
spec:
  protocol: widget
  config: { ... }        # handed to your program as request.Config
```

In Python: `iotsdk.serve_simulator(start)`.

## Testing what you build

- `go test` your driver against a simulator or a real server; the plugins'
  tests show the pattern.
- `iot_engine validate` checks a manifest folder without starting anything.
- Run the agent on your manifests with your package's simulator and call
  the routes: that is exactly what your users will do.

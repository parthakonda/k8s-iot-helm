# 20 - Write a driver

A driver adds a protocol. It is a small separate program, written with the
SDK; the agent starts it and talks to it. This page generates one, runs
it, and packages it - first in Go, then in Python - and then does the same
for a simulator.

The manifests in this folder use the protocol `widget`, which is what the
generated driver provides.

## Generate

```bash
mkdir -p installed/drivers
iot_engine/iot_engine new driver -sdk sdk/go -dir installed/drivers widget
```

```
Created installed/drivers/widget-driver

Next:
  cd installed/drivers/widget-driver
  go build -o widget-driver .
  iot_engine package build installed/drivers/widget-driver        # makes store/packages/widget-driver-0.1.0.tar.gz
```

`-sdk sdk/go` points the new module at the SDK in this repository. The
folder now holds:

```
installed/drivers/widget-driver/
  main.go         the driver: two kinds, Read and Write, with their schemas
  go.mod
  package.yaml    what the store needs to know
```

## Build

```bash
(cd installed/drivers/widget-driver && go build -o widget-driver .)
```

## Run it

As generated, the driver is a pretend device that keeps values in memory,
so it can be called at once:

```bash
IOT_ADMIN_TOKEN=demo iot_engine/iot_engine -dir examples/20-write-a-driver
```

```bash
curl -X POST http://localhost:8790/widget/value -d '{"key": "speed", "value": 42}'
```

```json
{"device":"widget-01","output":42}
```

```bash
curl 'http://localhost:8790/widget/value?key=speed'
```

```json
{"device":"widget-01","output":42}
```

The driver reports "not found", and the agent answers 404:

```bash
curl 'http://localhost:8790/widget/value?key=nothing'
```

```json
{"error":{"message":"device widget-01 has no value \"nothing\""}}
```

The agent knows the driver and its kinds:

```bash
curl -s -H 'Authorization: Bearer demo' http://localhost:8790/-/status
```

```json
"plugins": [{"name": "widget-driver", "version": "0.1.0", "protocol": "widget", "kinds": ["Read", "Write"], "running": true}]
```

## Make it yours

Open `installed/drivers/widget-driver/main.go`. Three places matter:

| Where | What to change |
|---|---|
| `Describe` | your protocol's kinds, and the schema of each kind's spec. The agent checks every workload against it before your driver sees it |
| `Open` | read the device's options. Do not connect yet |
| `Execute` | talk to the device at `c.device.Address`. Replace the in-memory map |

Return `iotsdk.DeviceError(err)` when the device cannot be reached,
`iotsdk.DeviceTimeout(err)` when it is too slow, `iotsdk.CallErrorf(...)`
when the call makes no sense, `iotsdk.NotFoundf(...)` when the thing asked
for is not there. They become 502, 504, 422 and 404.

Rebuild and restart the agent after each change. If your driver crashes,
only the calls to its devices fail, and it is started again on the next
call.

## The same in Python

```bash
rm -rf installed/drivers/widget-driver
iot_engine/iot_engine new driver -lang python -dir installed/drivers widget
```

```
installed/drivers/widget-driver/
  driver.py       the driver
  iotsdk.py       the SDK: one file, standard library only
  package.yaml
```

Nothing to build. Start the agent as above; the same calls give the same
answers:

```bash
curl -X POST http://localhost:8790/widget/value -d '{"key": "speed", "value": 42}'
```

```json
{"device":"widget-01","output":42}
```

## Package it

```bash
iot_engine/iot_engine package build installed/drivers/widget-driver
```

```
store/packages/widget-driver-0.1.0.tar.gz
sha256 1b775d026cf2a741e84cc8ec8eb69dfb2b961115556bcdc2a3a1334a0c8f65d0
```

(Your checksum will differ.) Rebuild the store's index, and it can be
installed by anyone who uses your store ([examples/store](../store/)):

```bash
iot_engine/iot_engine store index
```

For a compiled driver, set `platform` in `package.yaml` (for example
`linux/amd64`) and build one archive per platform.

## A simulator program

Most devices can be simulated in YAML ([docs/manifests.md](../../docs/manifests.md#simulators)).
When that is not enough:

```bash
iot_engine/iot_engine new simulator -sdk sdk/go -dir installed/drivers gizmo
```

```bash
(cd installed/drivers/gizmo-simulator && go build -o gizmo-simulator .)
```

With the folder in `installed/drivers`, a Simulator manifest can ask for it
by its protocol, and `config` is handed to your program:

```yaml
apiVersion: iot.phz/v1
kind: Simulator
metadata:
  name: gizmo-sim
spec:
  protocol: gizmo
  config:
    replies:
      PING: PONG
```

As generated it is a text device that answers from `replies`; talk to it
with a `telnet` Device.

## A device package: no code at all

If the device speaks a protocol the agent already has, you do not need a
driver, only manifests:

```bash
iot_engine/iot_engine new device -dir /tmp thermo
```

```bash
iot_engine/iot_engine -dir /tmp/thermo
```

```bash
curl http://localhost:8790/thermo/read
```

```json
{"device":"thermo-01","output":"23.5 C"}
```

The full guide: [docs/sdk.md](../../docs/sdk.md). The wire format, for
SDKs in other languages: [sdk/PROTOCOL.md](../../sdk/PROTOCOL.md).

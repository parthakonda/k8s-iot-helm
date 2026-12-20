# Configuration based unified device agent

Write YAML, get a device API. This project borrows the Kubernetes way of
working: you describe devices and what they can do in manifests, and one
generic engine turns them into a running HTTP agent. Templating follows Helm.

## Goal

The idea is to read the input from configuration (yaml) and execute commands
on devices and return back the results. Supporting a new device should mean
writing manifests, not code.

## How it maps to Kubernetes

| Kubernetes / Helm | Here | Where |
|---|---|---|
| Node | **Device**: one endpoint, with labels, a protocol and an address | `userspec/devices` |
| Pod / Deployment | **Workload**: one operation, e.g. `kind: ReadInputRegister` | `userspec/workloads` |
| Service | **Service**: an OpenAPI route that selects a workload by label | `userspec/services` |
| ConfigMap, Secret, `values.yaml` | the same | `userspec/configmap`, `secrets`, `values` |
| CRD schema | a JSON schema per kind; every manifest is validated | `iot_engine/spec/schemas` |
| Helm library chart (`define` / `include`) | reusable step blocks | `iot_engine/spec/protocols` |
| CSI / CNI driver | **Driver** ("piston"): one Go file per protocol | `iot_engine/pistons` |

A request flows like this:

```
HTTP route --selector--> Workload --deviceSelector--> Device --protocol--> Driver --> wire
 (Service)               render + validate            one at a time
```

## Quick start (no hardware needed)

You need Go 1.23 or newer. A simulator stands in for the two sample devices.

```bash
cd iot_engine
go run ./cmd/simulator
```

In a second terminal:

```bash
cd iot_engine
ModbusIp=127.0.0.1 ModbusPort=1504 TelnetIp=127.0.0.1 TelnetPort=8014 go run .
```

In a third:

```bash
curl http://localhost:8790/v1/sample-data
```

```json
{"device":"lasair-01","output":{"deviceInfo":{"calibrationdate":"2025-11-14","flowrate":283,"locationname":"Clean room A","productname":"Lasair III 310C","serialnumber":"SN12345"}}}
```

To check manifests without starting the server (like `helm lint`):

```bash
go run . -validate
```

## A worked example: from YAML to curl

**1. Declare the device** (`userspec/devices/lasair.yaml`). The address comes
from a ConfigMap, which in turn reads an environment variable.

```yaml
apiVersion: iot.phz/v1
kind: Device
metadata:
  name: lasair-01
  labels:
    model: lasair
spec:
  protocol: modbus
  address: "{{ .ConfigMap.lasair.host }}:{{ .ConfigMap.lasair.port }}"
  options:
    slaveId: 238
    timeout: 5s
```

**2. Describe what it can do** (`userspec/workloads/lasair/read-input-registers.yaml`).
Everything above `spec:` is static. The spec is a template rendered for each
request.

```yaml
apiVersion: modbus.iot.phz/v1          # protocol
kind: ReadInputRegister                # operation
metadata:
  name: lasair-read-input-registers
  labels:
    app: lasair
    action: read-input-registers
deviceSelector:                        # runs on every device with these labels
  matchLabels:
    model: lasair
inputs:                                # what the request may carry
  params:
    address: {type: integer, minimum: 0, maximum: 65535, default: 0}
    count:   {type: integer, minimum: 1, maximum: 125, default: 1}
    type:
      enum: [string, raw, number, uint16, int16, uint32, int32, float32, uint64, int64, float64]
      default: string
    byteOrder: {enum: [ABCD, CDAB, BADC, DCBA], default: ABCD}
spec:
  start: {{ .Params.address }}
  quantity: {{ .Params.count }}
  type: {{ .Params.type }}
  byteOrder: {{ .Params.byteOrder }}
```

**3. Expose it** (`userspec/services/services.json`), by label:

```json
"/v1/read-input-register": {
  "get": {
    "spec": { "selector": { "matchLabels": { "app": "lasair", "action": "read-input-registers" } } }
  }
}
```

**4. Call it.**

```bash
curl "http://localhost:8790/v1/read-input-register?address=222&count=2&type=uint32"
```

```json
{"device":"lasair-01","output":283}
```

Bad input never reaches the device:

```bash
curl "http://localhost:8790/v1/read-input-register?address=-1"
```

```json
{"error":{"message":"invalid input","details":["params.address: Must be greater than or equal to 0"]}}
```

See [Usage.md](Usage.md) for the full manifest reference: every kind, the
template data, multi-step Actions and how to address one of several devices.

## Responses

A successful call answers `200` with `{"device": ..., "output": ...}`, plus
`"steps"` for an Action. Errors answer `{"error": {"message": ..., "details": [...]}}`:

| Status | Meaning |
|---|---|
| 400 | The request is wrong: missing or invalid input, or it is unclear which device is meant |
| 404 | No such device or database row |
| 422 | The call cannot be carried out as asked, e.g. a quantity that does not fit the type |
| 500 | A manifest is at fault: its template failed or rendered something invalid |
| 502 | The device is unreachable or answered with an error |
| 503 | The caller gave up while waiting for a busy device |
| 504 | The device did not answer in time |

## Design notes

- **Fail at startup, not on a request.** All manifests are loaded, validated
  against their schemas and cross-checked (selectors, kinds, device options)
  before the server starts. Devices are *not* contacted at startup, so an
  offline device does not stop the agent.
- **Connections are lazy and self-healing.** A driver connects on first use
  and reconnects after a failure.
- **One workload at a time per device.** Requests for the same device queue
  up, so the steps of two requests never interleave on the wire.
- **Two rendering moments.** ConfigMaps, Secrets and Devices are rendered
  once at startup (like `helm install`). Workload specs are parsed once and
  rendered per request with the request's inputs.

## Project layout

```
iot_engine/
  main.go            flags, start-up
  api/               HTTP: router, controller, middleware
  engine/            load + cross-check manifests; render, validate, execute
  resolvers/         schemas, workloads, services, input declarations
  loaders/           values, ConfigMaps, Secrets, Devices, template library
  pistons/           protocol drivers: modbus, telnet, database
  contrib/           template functions - a good place to contribute
  simulators/        fake devices for development and tests
  spec/              system spec: schemas and template blocks (built into the binary)
  userspec/          sample user spec: devices, workloads, services, ...
```

### Adding a protocol

1. Add a file in `pistons/` that implements `Driver` (`Protocol`, `Kinds`,
   `Open`) and calls `Register` from `init`.
2. Add one JSON schema per kind under `spec/schemas`.

Nothing in the engine changes. `pistons/telnet.go` is the shortest example.

## Tests

```bash
cd iot_engine
go test ./...
```

The tests run the sample manifests against the simulators, through the HTTP
API. The database tests need a PostgreSQL server and are skipped unless
`IOT_TEST_DB_ADDR` (plus `IOT_TEST_DB_NAME`, `IOT_TEST_DB_USER`,
`IOT_TEST_DB_PASSWORD`) is set.

## Packages used

- Gin - web framework for exposing the API
- text/template + sprig - the template engine, with Helm's function library
- gojsonschema - validates manifests and request inputs
- goburrow/modbus - Modbus TCP
- net (built in) - Telnet over TCP sockets
- lib/pq + squirrel - PostgreSQL
- zap - logging

## Development Plan

We're symmetrically trying out both `breadth` and `depth`. So that we can quickly change/update the approach.

### Phase - 1
In this phase we will try with `single protocol` (kind) with `single device` and try to see most of the
actions are accomodated or not. We're trying with Telnet protocol for balance agent.

- [x] Project Setup
- [x] List various required packages
- [x] Reading Yaml
- [x] Dynamic routing with Yaml
- [x] Execute commands dynamically from user
- [x] Integrate Template Engine (for input & output response formatting)

### Phase - 2
In this phase we will try with `single protocol` (kind) with `multiple devices`. The goal of this phase is to validate that the arranged pattern is suitable for other devices of same protocol or not. And try different variations of api.

### Phase - 3
In this phase we'll try to simulate the pattern with `multiple protocols` with `single device` available. And identify common pattern and make the attributes standardise.

### Phase - 4
- [x] Organize code clearly with seperate packages
- [x] Have a `contrib` package which is for open source contribution.
- [x] Change from synchronous execution to channel + async to sync way of executing things
- [x] Add support for configmaps
- [x] Add support for secrets
- [x] Add support for auto-discover kind
- [x] Device resource, label selectors and pluggable drivers
- [x] Schema validation at startup and declared request inputs
- [x] Tests against simulated devices
- [ ] Add support for jobs (These are helpful to get the heartbeat for X seconds)
- [ ] Add support for hooks for extending the core
- [ ] Add code-conduct for repo
- [ ] Add style-guide and linter to the repo.

### Phase - 5
- [x] Cli support
- [x] Abstract all the underlying code

Example:

`iotagent help`
```
list - lists all the available agents
create - creates new agent
remove - removes the agent
install - installs the agent
describe - describe all the details of agent
deploy - deploys the agent
run - runs the agent
```

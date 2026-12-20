# Manifests

An agent's behaviour is a folder of manifests. This page is the reference
for writing them. The samples live in `iot_engine/userspec`; with tenants,
each tenant has such a folder of its own (see [tenants.md](tenants.md)).

```
userspec/
  values/      plain values, as in Helm            -> .Values
  configmap/   settings                            -> .ConfigMap.<name>.<key>
  secrets/     sensitive settings                  -> .Secret.<name>.<key>
  devices/     the endpoints to talk to
  workloads/   what the devices can do
  services/    the HTTP routes (OpenAPI)
  jobs/        workloads run on a schedule or on incoming messages
  simulators/  stand-ins for devices, run by the agent
```

Check your manifests at any time, without starting the server:

```bash
go run . -validate
```

## Step 1 - Declare your devices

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

`labels` are how workloads find the device. `options` depend on the protocol;
a misspelled option stops the agent at startup.

The options of every protocol are listed in [protocols.md](protocols.md).

A database (PostgreSQL, MySQL / MariaDB, SQLite) is declared as a Device
too, with `protocol: database`.

Device, ConfigMap and Secret manifests are templates, rendered once at
startup. Use them to keep addresses and passwords out of the manifests:

```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: lasair
data:
  host: {{ env "ModbusIp" | default "192.168.2.0" | quote }}
  port: {{ env "ModbusPort" | default "1504" }}
```

A Secret's `data` is base64, as in Kubernetes; `stringData` is plain text.
Give ConfigMaps and Secrets names without dashes, so that
`.ConfigMap.<name>` works in templates.

## Step 2 - Define your workloads

A workload is one thing a device can do.

```yaml
apiVersion: modbus.iot.phz/v1     # <protocol>.iot.phz/v1
kind: ReadCoil                    # one of the protocol's kinds
metadata:
  name: lasair-read-coils         # unique
  labels:                         # services select the workload by these
    app: lasair
    action: read-coils
deviceSelector:                   # devices the workload runs on
  matchLabels:
    model: lasair
inputs:                           # optional: what the request may carry
  params:
    address: {type: integer, minimum: 0, maximum: 65535, default: 1}
    count:   {type: integer, minimum: 1, maximum: 2000, default: 1}
spec:                             # a template, rendered per request
  start: {{ .Params.address }}
  quantity: {{ .Params.count }}
```

Everything above `spec:` is static: no template expressions there. From
`spec:` down, the file is a Go template with
[sprig](https://masterminds.github.io/sprig/) functions, as in Helm.

### Kinds

Each protocol has its own kinds. They are all described in
[protocols.md](protocols.md): Modbus, Telnet, serial, SCPI, HTTP and SQL are
built in; MQTT, SNMP, OPC UA, CoAP, Kafka and WebSocket are plugin drivers
from the store. Any
protocol also has `Action`, see below.

### Template data

| Name | What |
|---|---|
| `.Params` | query string and path parameters |
| `.Data` | the JSON request body |
| `.Values`, `.ConfigMap`, `.Secret` | from the folders above |
| `.Device` | `name`, `labels`, `protocol`, `address` of the device in use |
| `.Simulator` | in Device and Job manifests: `address`, `host`, `port` of each simulator |

A reference to something that does not exist is an error, not an empty
string. Use `Read` for optional values: `{{ Read .Data "volume" 0 }}`.

Besides [sprig](https://masterminds.github.io/sprig/)'s functions there
are a few for device work:

| Function | Use |
|---|---|
| `Read map "key" default` | an optional value |
| `timeToInt "HH:MM:SS"` | seconds |
| `regU32 $r 11`, `regF32 $r 11` | a 32-bit number or float from a list of registers (read with `type: raw`), starting at item 11. A third argument `"CDAB"` takes the low half first |
| `regText $r 0 15` | text, two characters per register, up to the first NUL |
| `regUTF16 $r 27 16`, `toUTF16 "name" 16` | text with one 16-bit character per register, and back |
| `regHi $v`, `regLo $v`, `regBit $v 3` | the upper byte, the lower byte, one bit of a register |
| `pause "200ms"` | wait between two device calls (at most 10 s) |
| `reject "message"` | refuse the request with a 400, for a check that the declared inputs cannot express |

[catalog/devices/metone-6000](../catalog/devices/metone-6000) uses all of
them: it reads a block of registers once and takes it apart.

When you put text into YAML, pipe it through `toJson` (or `quote`) so that
characters like `:` and `#` cannot break the document:

```yaml
value: {{ printf "D \"%s\"" .Data.message | toJson }}
```

### Inputs

Declare what a request may carry and it is checked before the template runs
and before anything is sent to the device. A bad request gets a `400` that
lists every problem.

```yaml
inputs:
  params:                 # query string and path parameters
    address: {type: integer, minimum: 0, default: 0}
  data:                   # JSON body
    sampleperiod: {type: string, pattern: '^\d+:[0-5]\d:[0-5]\d$', required: true}
    volumeunits:  {enum: [L, CF, CM]}
```

Each field is a [JSON Schema](https://json-schema.org/) for the value, plus
two extra keys: `required` and `default`. Query parameters arrive as text and
are converted to the declared `type` (`integer`, `number`, `boolean`).
Fields you do not declare are passed through unchecked.

### Actions: several steps in one call

`kind: Action` runs steps in order on one device and then answers with
`spec.return`. Use the blocks in `iot_engine/spec/protocols` for the steps:

```yaml
apiVersion: modbus.iot.phz/v1
kind: Action
metadata:
  name: lasair-start-sample
  labels: {app: lasair, action: start-sample}
deviceSelector:
  matchLabels: {model: lasair}
spec:
  steps:
    - name: Set DelayTime
      {{- include "WriteRegister" (dict "start" 3 "data" (timeToInt .Data.delaytime)) | nindent 6 }}
    - name: Set DataCollection
      {{- include "WriteCoil" (dict "start" 0 "data" 1) | nindent 6 }}
  return: Sample Started
```

`include` inserts a block as text. `render` runs a block on the device *while
the manifest is rendered* and gives you the device's answer, which is handy
for building a response out of several reads:

```yaml
spec:
  return:
    serialnumber: {{ render "ReadInputRegister" (dict "start" 204 "quantity" 7) | toJson }}
    flowrate: {{ render "ReadInputRegister" (dict "start" 222 "quantity" 2 "type" "number") }}
```

The device is reserved for the whole Action, so no other request gets in
between the steps. If a step fails, the Action stops there.

With `apiVersion: iot.phz/v1` an Action talks to no device and can only
`return` (see `userspec/workloads/lasair/static.yaml`).

## Step 3 - Link it with a service to expose it as an API

Services are an OpenAPI document. Each operation selects its workload by
label:

```json
{
  "openapi": "3.0.0",
  "info": { "version": "1.0.0", "title": "agent api" },
  "paths": {
    "/v1/read-coil": {
      "get": {
        "summary": "read coils",
        "spec": {
          "selector": { "matchLabels": { "app": "lasair", "action": "read-coils" } }
        },
        "responses": { "200": { "description": "api result." } }
      }
    }
  }
}
```

The labels must match exactly one workload; the agent refuses to start
otherwise.

If the operation has a `requestBody` with an `application/json` schema, the
body is validated against it.

### More than one device

When a workload's `deviceSelector` matches several devices, the request has
to say which one. Put `{device}` in the path, or pass `?device=`:

```json
"/api/v1/devices/{device}/sample-data": { "get": { "spec": { "selector": { "matchLabels": { "app": "lasair", "action": "sample-data" } } } } }
```

```bash
curl http://localhost:8790/api/v1/devices/lasair-01/sample-data
```

With a single matching device no name is needed. Other path parameters
(`/device-model/{id}`) arrive in `.Params`.

## Jobs: without an HTTP request

A Job runs a chain of workloads on a schedule, or once for every message a
subscription delivers. Put Jobs in the `jobs/` folder.

```yaml
apiVersion: iot.phz/v1
kind: Job
metadata:
  name: counter-to-broker
spec:
  trigger:
    every: 30s                       # or  cron: "*/5 * * * *"
  pipeline:
    - selector: {matchLabels: {package: lasair-counter, action: sample-data}}
    - selector: {matchLabels: {app: broker, action: publish-reading}}
  timeout: 1m                        # longest one run may take (the default)
```

- Each step picks exactly one workload by label, like a route does.
- A step receives what the step before it produced: the device's name as
  `.Data.device` and the result as `.Data.output`. A step's own `params`
  and `data` are fixed inputs.
- When the first step of a scheduled job matches several devices and names
  none (`device: lasair-02`), the job runs once per device.
- A failing step is counted, logged and shown in the status; the job keeps
  running.

To react to incoming data, trigger the job with a subscription workload
(a *stream* kind, such as MQTT `Subscribe`):

```yaml
spec:
  trigger:
    subscribe:
      selector: {matchLabels: {app: broker, action: listen-commands}}
  pipeline:
    - selector: {matchLabels: {app: balance, action: show-text}}
```

The first step sees each message as `.Data.output` (for MQTT:
`.Data.output.topic` and `.Data.output.payload`). A lost subscription is
set up again, with a growing pause between attempts. If the pipeline is
slower than the messages arrive, up to 256 wait in a queue and the rest are
dropped and counted.

Stream kinds cannot be HTTP routes.

## Simulators

A Simulator is a stand-in for a device that the agent runs itself. Put
them in the `simulators/` folder.

```yaml
apiVersion: iot.phz/v1
kind: Simulator
metadata:
  name: lasair-sim
spec:
  protocol: modbus
  listen: 127.0.0.1:0        # the default; port 0 picks a free one
  autoStart: true            # the default
  config:
    inputRegisters:
      - {address: 204, registers: 7, string: "SN12345"}
      - {address: 200, values: [14, 11, 2025]}
      - {address: 222, type: uint32, value: 283}
    coils:
      - {address: 0, value: true}
    onWrite:                   # react when a holding register is written
      - {address: 104, value: 1, holdingRegisters: [{address: 1200, value: 3}]}
```

Simulators start before the Devices are read, so a Device can point at one
whatever port it got:

```yaml
spec:
  protocol: modbus
  address: {{ (index .Simulator "lasair-sim").address | quote }}
```

Or fall back to the simulator only when no real address is configured:

```yaml
  address: {{ Read .Values "lasairAddress" (index .Simulator "lasair-sim").address | quote }}
```

| `protocol` | `config` |
|---|---|
| `modbus` | `transport` (`tcp` or `rtu-over-tcp`), `inputRegisters`, `holdingRegisters` (entries with `address` and `values`, or `string` + `registers`, or `value` + `type`), `coils`, `discreteInputs` (entries with `address` and `value` or `values`), `onWrite` (entries with the written `address`, optionally its `value`, and the `holdingRegisters` / `inputRegisters` to set in answer) |
| `telnet`, `scpi`, `line` | `replies` (command → reply), `patterns` (list of `match` regular expression and `reply`, where `$1` is the first group), `default` (reply to anything else; omit to stay silent) |
| `http` | `routes`: list of `method`, `path`, `status`, and `json` or `text` |
| from a simulator package | whatever that simulator documents (see [sdk.md](sdk.md)) |

A simulator listens on `127.0.0.1` only, unless the operator starts the
agent with `-simulators-any-address`.

Simulators can be switched off and on while the agent runs - from the
dashboard or the API (see [operations.md](operations.md)) - to rehearse a
device failure. A simulator that was given a free port keeps it.

## Run it

```bash
go run . \
  -services userspec/services -workloads userspec/workloads -devices userspec/devices \
  -configmaps userspec/configmap -secrets userspec/secrets -values userspec/values \
  -jobs userspec/jobs -simulators userspec/simulators
```

These are the defaults, so from `iot_engine/` a plain `go run .` does the
same. When the folders sit side by side under one folder, `-dir <folder>`
names them all at once. To run several tenants, see [tenants.md](tenants.md). `-schema` and `-bindings` replace the built-in schemas and template
blocks. The agent listens on `AppHost`:`AppPort` (default `0.0.0.0:8790`);
see `.env.example` for all environment variables the samples read.

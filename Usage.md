# Writing an agent

An agent is a folder of manifests. This page is the reference for writing
them. The samples live in `iot_engine/userspec`.

```
userspec/
  values/      plain values, as in Helm            -> .Values
  configmap/   settings                            -> .ConfigMap.<name>.<key>
  secrets/     sensitive settings                  -> .Secret.<name>.<key>
  devices/     the endpoints to talk to
  workloads/   what the devices can do
  services/    the HTTP routes (OpenAPI)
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

| Protocol | Options |
|---|---|
| `modbus` | `slaveId` (default 1), `timeout` (5s), `idleTimeout` (60s) |
| `telnet` | `timeout` (5s), `terminator` (`"\r\n"`), `settle` (50ms), `onConnect` (a command sent right after connecting) |
| `database` | `name` (required), `user`, `password`, `sslmode` (`disable`), `timeout` (5s) |

A PostgreSQL database is declared as a Device too, with `protocol: database`.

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

protocol: `modbus`

| Kind | Spec | Returns |
|---|---|---|
| `ReadCoil` | `start`, `quantity` | `true`/`false`, or a list |
| `ReadInputRegister`, `ReadHoldingRegister` | `start`, `quantity`, `type`, `byteOrder` | depends on `type` |
| `WriteCoil` | `start`, `data` (`true`/`false` or `1`/`0`) | the value written |
| `WriteRegister` | `start`, `data` (a number; fractions are cut off) | the value written |

Register `type`: `string` (default; text without trailing NULs), `raw` (list
of 16-bit numbers), `number` (up to 4 registers as one unsigned number),
`uint16`, `int16`, `uint32`, `int32`, `float32`, `uint64`, `int64`, `float64`.
When `quantity` covers several values of a sized type you get a list.
`byteOrder`: `ABCD` (default, big endian), `CDAB` (word swap), `BADC` (byte
swap), `DCBA` (little endian).

protocol: `telnet`

| Kind | Spec | Returns |
|---|---|---|
| `Read` | `command.value` | the device's reply |
| `Write` | `command.value` | nothing; it does not wait for a reply |

A command is one line; line breaks in it are refused.

protocol: `database`

| Kind | What it does |
|---|---|
| `CreateAPI` | inserts the JSON body as a row and returns the row |
| `ReadAPI` | lists rows (`?page=`, `?limit=`, `?orderBy=name` or `-name`); with the lookup parameter (`?id=7`) returns one row |
| `UpdateAPI` | updates the row named by the lookup parameter with the JSON body |
| `DeleteAPI` | deletes the row named by the lookup parameter |
| `CrudAPI` | all four: GET reads, POST creates, PUT / PATCH update, DELETE deletes |

Spec: `table` (required), `lookup` (default `id`), `orderBy`, `limit` (default
page size, 20).

Any protocol: `Action`, see below.

### Template data

| Name | What |
|---|---|
| `.Params` | query string and path parameters |
| `.Data` | the JSON request body |
| `.Values`, `.ConfigMap`, `.Secret` | from the folders above |
| `.Device` | `name`, `labels`, `protocol`, `address` of the device in use |

A reference to something that does not exist is an error, not an empty
string. Use `Read` for optional values: `{{ Read .Data "volume" 0 }}`.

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

## Run it

```bash
go run . \
  -services userspec/services -workloads userspec/workloads -devices userspec/devices \
  -configmaps userspec/configmap -secrets userspec/secrets -values userspec/values
```

These are the defaults, so from `iot_engine/` a plain `go run .` does the
same. `-schema` and `-bindings` replace the built-in schemas and template
blocks. The agent listens on `AppHost`:`AppPort` (default `0.0.0.0:8790`);
see `.env.example` for all environment variables the samples read.

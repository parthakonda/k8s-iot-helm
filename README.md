# An IoT suite built the Kubernetes way

Describe devices and what they can do in YAML; get a running, monitored,
multi-tenant device API. Extend it with drivers, simulators and device
packages that anyone can write with the SDK and share through a store.

The ideas are borrowed from Kubernetes and Helm:

| Kubernetes / Helm | Here |
|---|---|
| Node | **Device**: one endpoint, with labels, a protocol and an address |
| Pod / Deployment | **Workload**: one operation, e.g. `kind: ReadInputRegister` |
| Service | **Service**: an OpenAPI route that selects a workload by label |
| CronJob | **Job**: workloads run on a schedule, or for every message of a subscription |
| Namespace | **Tenant**: an isolated set of manifests with its own routes and API keys |
| ConfigMap, Secret, `values.yaml` | the same |
| CRD schema | a JSON schema per kind; every manifest is validated |
| CSI / CNI driver | **Driver**: built in, or a plugin program written with the SDK |
| Helm chart + chart repository | **Package** + **Store**: drivers, device packages, simulators, apps |

```
                        ┌──────────────────────── agent ────────────────────────┐
 HTTP ──► /t/<tenant>/… │ Service ─► Workload ─► Device ─► Driver ──────────────┼──► device
          API key       │ (route)    render +    one call   built in: modbus,   │
                        │            validate    at a time  telnet, serial, …   │
 schedule / message ──► │ Job ─► pipeline of workloads      plugin: mqtt, snmp… │
                        │                                                       │
 operator ──► /-/…      │ status · metrics · dashboard · reload · simulators    │
                        └───────────────────────────────────────────────────────┘
        store ──► packages: drivers · device packages · simulators · apps
```

## Try it in three minutes (no hardware needed)

With Docker, one command starts the whole suite - store, two agents, edge
manager: see [docs/docker.md](docs/docker.md). Without Docker, read on.

You need Go 1.23 or newer.

```bash
scripts/build-store.sh
```

That builds the agent, the plugin drivers and the sample packages into
`./store`. Serve the store:

```bash
iot_engine/iot_engine store serve
```

Open http://localhost:8791 to browse it. In a second terminal, install a
device package into an empty folder and run the agent:

```bash
mkdir demo && cd demo
../iot_engine/iot_engine store install lasair-counter
```

```bash
../iot_engine/iot_engine store install sics-balance
```

(There is also `metone-6000`, a MET ONE 6000 series particle counter: see
[its page](catalog/devices/metone-6000/README.md).)

```bash
IOT_ADMIN_TOKEN=demo ../iot_engine/iot_engine
```

Each package brings a simulator of its device, so this works as it is:

```bash
curl http://localhost:8790/lasair/sample-data
```

```json
{"device":"lasair-01","output":{"deviceInfo":{"calibrationdate":"2025-11-14","flowrate":283,"locationname":"Clean room A","productname":"Lasair III 310C","serialnumber":"SN12345"}}}
```

```bash
curl http://localhost:8790/balance/weight
```

```json
{"device":"balance-01","output":"S D      12.3456 g"}
```

The dashboard is at http://localhost:8790/-/ui (token: `demo`). Switch a
simulator off there and watch its device go down.

![The agent's dashboard with one device down](docs/screenshots/dashboard-device-down.png)

More pictures: [docs/screenshots.md](docs/screenshots.md).

## Examples

[`examples/`](examples/) has a runnable setup for every feature and every
protocol, each with step-by-step instructions and the output to expect:
a first device, Modbus, jobs, tenants, HTTP, SCPI, a database, MQTT, SNMP,
OPC UA, CoAP, Kafka, WebSocket, writing a driver, the store, and watching
several agents.

## What is in the box

| Part | What it does | Guide |
|---|---|---|
| **Agent** (`iot_engine/`) | Loads manifests, validates them, serves the routes, runs the jobs | [docs/manifests.md](docs/manifests.md) |
| **Tenants** | One agent, many isolated customers or sites | [docs/tenants.md](docs/tenants.md) |
| **Simulators** | Stand-ins for devices, declared in YAML or written with the SDK | [docs/manifests.md](docs/manifests.md#simulators) |
| **Drivers** | Modbus, Telnet, serial, SCPI, HTTP, SQL built in; MQTT, SNMP, OPC UA, CoAP, Kafka, WebSocket as plugins | [docs/protocols.md](docs/protocols.md) |
| **Store** | Package, sign, publish, browse and install drivers, device packages, simulators, apps | [docs/store.md](docs/store.md) |
| **SDK** (`sdk/`) | Write drivers and simulators in Go or Python; scaffold with `iot_engine new` | [docs/sdk.md](docs/sdk.md) |
| **Monitoring** | Status API, Prometheus metrics, dashboard, and the edge-manager app for many agents | [docs/operations.md](docs/operations.md) |

What is finished, what is verified against real equipment, and what is not
built yet is listed plainly in [docs/status.md](docs/status.md).

## Repository layout

```
iot_engine/    the agent and its command line (Go module)
  api/           HTTP: tenant routes, operator endpoints, dashboard
  platform/      plugins + one engine per tenant; status and metrics
  engine/        load and cross-check manifests; render, validate, execute; jobs; simulators
  resolvers/     schemas, workloads, services, input declarations
  loaders/       values, ConfigMaps, Secrets, Devices, template library
  pistons/       drivers: modbus, telnet, serial, scpi, http, database; the plugin host
  simulators/    simulated devices
  packages/      package format        store/   index, server, client
  spec/          schemas of all kinds and reusable template blocks (built into the binary)
  userspec/      sample manifests for a single tenant
sdk/go/        Go SDK (its own module, no dependencies)
sdk/python/    Python SDK (one file, standard library only)
plugins/       drivers built with the SDK: mqtt, snmp, opcua, coap, kafka, websocket
apps/          programs that run next to agents: edge-manager
catalog/       device packages for the store
scripts/       build-store.sh
Dockerfile, docker-compose.yml, docker/   the whole suite in containers
examples/      a runnable example, with instructions, for every feature and protocol
docs/          guides and screenshots
```

## Commands

```
iot_engine [serve]              run the agent (-dir <folder> for one tenant, -tenants <folder> for several)
iot_engine validate             check every manifest and exit
iot_engine tenant create        add a tenant and print its API key
iot_engine new driver|simulator|device <name>
                                write a working starting point for an extension
iot_engine package build        pack a folder into a package archive
iot_engine store serve|index|keygen|publish
                                host, rebuild, sign and fill a store
iot_engine store search|install|uninstall|list
                                find and install packages
```

Every command explains its flags with `-h`.

## Tests

```bash
cd iot_engine && go test ./...
```

```bash
cd plugins && go test ./...
```

The tests run the real manifests against simulated devices through the HTTP
API. Tests that need a real server (PostgreSQL, MariaDB, mosquitto, snmpd)
are skipped unless one is available; [docs/status.md](docs/status.md) says
how each driver was verified.

# Status

What exists, how each part was checked, and what is not there yet. Nothing
on this page has been run against real industrial hardware; where a real
server or broker was used, it says so.

## The platform

| Part | State | How it was checked |
|---|---|---|
| Manifests: Device, Workload, Service, Action, ConfigMap, Secret, values | working | automated tests over the sample manifests, through the HTTP API |
| Validation at startup, declared inputs, error statuses | working | tests feed bad manifests and bad requests and check each message |
| Jobs: `every`, `cron`, `subscribe` triggers, pipelines | working | tests with simulated devices; an end-to-end test over a real mosquitto broker. `cron` schedules are parsed and validated but no test waits for a real minute to tick |
| Tenants: isolation, API keys, protocol limits, reload | working | tests with several tenants check that keys, secrets and status do not cross |
| Simulators from manifests: Modbus, text, HTTP | working | tests; they are also what most other tests talk to |
| Simulator programs (SDK) | working | the generated simulator is built and run by the tests |
| Monitoring: status, metrics, dashboard | working | tests check the API and metrics. The dashboard was driven with a real browser to take the [screenshots](screenshots.md) - signing in, stopping and starting a simulator - which found and fixed three display bugs; there is no automated browser test that would catch the next one |
| Plugin drivers: host, crash recovery, streams | working | tests, including killing a plugin mid-call, under Go's race detector |
| Go SDK, Python SDK, `new` scaffolding | working | the tests generate, build, package, install and run a Go driver, a Python driver, a simulator and a device package |
| Store: packages, signed index, server, install | working | tests for signing, tampering, unsafe archives, publishing; the full flow was also run by hand with the built binaries. The store's web page was checked in a real browser for the screenshots, but has no automated browser test |
| edge-manager app | first version | tests against fake agents, and run against two real agents for the screenshots. It watches and reloads; it does not push manifests or packages |
| Docker image and Compose file | working | built and started with Docker 29 / Compose 5 on Linux amd64: every service healthy, packages installed from the store, metrics profile, own manifest folder, signed store. **Not checked** on arm64 or Docker Desktop; see [docker.md](docker.md) |
| Examples | 16 | the seven that need no server are run by the tests, which check the answers shown in their pages; the plugin-protocol ones are loaded by the tests and were run by hand against mosquitto, snmpd, an asyncua server, libcoap and a WebSocket server. **The Kafka example was not run** (no broker) |

## Drivers

| Protocol | Kinds | Checked against |
|---|---|---|
| modbus (TCP, RTU over TCP) | all | the simulator in this repository |
| modbus (RTU on a serial port) | all | the simulator over a pseudo-terminal. **Not** on a physical RS-485 line; `ascii` transports are offered by the library but have no test here |
| telnet | all | the simulator |
| serial | all | the simulator over a pseudo-terminal. **Not** on a physical serial port |
| scpi | all | the text simulator. **Not** a real instrument |
| http | all | Go's test HTTP server |
| database | all | SQLite (always), PostgreSQL 16 and MariaDB 10.11 (real servers, on the machine this was built on) |
| mqtt | Publish, Subscribe | an embedded broker in the tests, and a real mosquitto 2.0 |
| snmp | Get, Walk, Set | a small agent in the tests; Get and Walk also against a real net-snmp `snmpd` (v2c). **v3 options are validated but no v3 exchange was tested** |
| websocket | Send, Request, Listen | a WebSocket server in the tests |
| opcua | ReadNode, WriteNode, Subscribe | the client library's own server in the tests; read and write also against a Python `asyncua` server, a separate implementation. **Security policy `None` only; username login is implemented but was not exercised, because neither test server offers it** |
| coap | Get, Post, Put, Delete, Observe | the library's server in the tests; Get also against libcoap's example server. **No DTLS** |
| kafka | Produce, Consume | franz-go's fake cluster (`kfake`). **Not a real Kafka broker; SASL and TLS options are untested** |

The two sample devices (a particle counter over Modbus, a balance over
Telnet) have only ever been run against simulators here. Their manifests
came from the original project; register addresses and commands are
unchanged, but please check them against the real devices before relying
on them.

**MET ONE 6000 particle counter** (`catalog/devices/metone-6000`): written
from the register map in the manufacturer's manual and checked against a
simulator written from the same map, over Modbus TCP, RTU over TCP and RTU
on a pseudo-terminal. **Not run against a real counter.** The manual leaves
some encodings open; the package's README lists each assumption and how to
check it. The MET ONE 3400 is not covered.

## Not built yet

**Protocols.** These were asked for and are not done:

| Protocol | Note |
|---|---|
| AMQP (RabbitMQ) | a driver was written, but RabbitMQ would not run reliably on the machine this was built on, so it could not be checked and is **not included**. It is a small plugin with a `Publish` kind and a `Consume` stream, like the Kafka one |
| Siemens S7, EtherNet/IP | fit as plugins; they need a PLC or a trustworthy simulator to check against, and the Python simulators for both failed to install here |
| BACnet/IP | Go libraries are immature; needs evaluation |
| CAN bus / CANopen | needs a CAN interface to develop against |
| BLE | needs a Bluetooth adapter; sensors that go through a gateway work today over MQTT |
| Zigbee, Z-Wave, LoRaWAN (native) | not planned as native drivers: use their MQTT gateways with the mqtt driver, as [protocols.md](protocols.md#mqtt) describes. This path is documented but was not run against a real gateway |
| OPC UA extras | message security (signing, encryption, certificates) and method calls |

Each of these is a self-contained piece of work with the SDK
([sdk.md](sdk.md)); none needs a change to the agent.

**Platform.**

- No way to edit manifests through the API or a web page: they are files.
  The edge manager cannot yet push manifests or packages to agents.
- No per-tenant quotas, rate limits or network policy
  ([tenants.md](tenants.md#what-isolation-means-here)).
- No accounts or roles: one admin token per agent, API keys per tenant,
  one publish token per store.
- The agent does not terminate TLS.
- Plugins run with the agent's operating-system rights. Installing a driver
  means trusting its publisher; the store's signatures tell you who that
  is, not whether the code is safe.
- Device state is "the outcome of the latest call". There is no desired
  state that the agent reconciles a device towards, which is the part of
  the Kubernetes model this project has not adopted yet.
- No high availability: one agent process, state in memory.

## Things to know

- Go 1.23 or newer builds everything. Dependencies are pinned to versions
  that do not need a newer toolchain.
- The Go SDK's import path is
  `github.com/parthakonda/k8s-iot-helm/sdk/go`. Until that path is
  reachable by `go get` from your network (the repository public and this
  work on its default branch), generate drivers with
  `iot_engine new driver -sdk <path to sdk/go>`.

# Examples

Each folder is a small, complete setup that you can run as it is. Every
command and every output shown in these pages was produced by running it.

## Before you start

You need Go 1.23 or newer. Build the agent once, from the repository root:

```bash
(cd iot_engine && go build -o iot_engine .)
```

All commands in the examples are run **from the repository root**. An
example is started with `-dir`, which points the agent at the example's
folder:

```bash
iot_engine/iot_engine -dir examples/01-first-device
```

The agent listens on http://localhost:8790. Stop it with `Ctrl+C` before
starting the next example. To choose the admin token (for the dashboard at
http://localhost:8790/-/ui and the `/-/` endpoints) set it yourself:

```bash
IOT_ADMIN_TOKEN=demo iot_engine/iot_engine -dir examples/03-jobs
```

To check an example without starting it:

```bash
iot_engine/iot_engine validate -dir examples/02-modbus
```

## Start here: no hardware, nothing to install

These bring their own simulated devices.

| Example | What it shows |
|---|---|
| [01-first-device](01-first-device/) | The four manifests behind a route: Simulator, Device, Workload, Service. Request input and how mistakes are reported |
| [02-modbus](02-modbus/) | Typed register reads, writes, several reads in one answer (`render`), several writes in one call (`Action`) |
| [03-jobs](03-jobs/) | Work without a request: a Job on a schedule, over several devices, feeding a webhook. Monitoring it |
| [04-tenants](04-tenants/) | Two isolated tenants on one agent, API keys, reloading one tenant |
| [05-http](05-http/) | Calling a REST device or gateway; Secrets |
| [06-scpi](06-scpi/) | A lab instrument: queries, commands, turning text into numbers |
| [07-database](07-database/) | A database table as a REST resource (SQLite here; PostgreSQL and MySQL work the same) |

## Protocols from the store

These use plugin drivers, and a server to talk to. Install the drivers
first ([how](store/)), then follow the example's page: each says how to
start a local server to try it against.

| Example | Driver | Tried against |
|---|---|---|
| [10-mqtt](10-mqtt/) | `mqtt-driver` | mosquitto |
| [11-snmp](11-snmp/) | `snmp-driver` | net-snmp's `snmpd` |
| [12-opcua](12-opcua/) | `opcua-driver` | the Python server in the folder |
| [13-coap](13-coap/) | `coap-driver` | libcoap's `coap-server` |
| [14-kafka](14-kafka/) | `kafka-driver` | **not run**: it needs a Kafka broker, which was not available when these pages were written. The manifests are validated |
| [15-websocket](15-websocket/) | `websocket-driver` | the Python server in the folder |

## Building and sharing

| Example | What it shows |
|---|---|
| [20-write-a-driver](20-write-a-driver/) | Generate a driver (Go or Python), build it, call it, package it; generate a simulator program |
| [store](store/) | Build a store, browse it, sign it, install from it, publish to it |
| [fleet](fleet/) | Watch several agents on one page with the edge manager |

The reference for everything used here is in [docs/](../docs/): manifests,
protocols, tenants, the store, the SDK and operations.

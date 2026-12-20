# The store

Where drivers, device packages, simulators and apps are shared. This page
builds a store from this repository, browses it, signs it, installs from
it and publishes to it.

![The store's web page](../../docs/screenshots/store.png)

## Build one

```bash
scripts/build-store.sh
```

```
Building the agent
Building coap
Building kafka
Building mqtt
Building opcua
Building snmp
Building websocket
Building edge-manager
Packing lasair-counter
Packing metone-6000
Packing sics-balance
store/index.json: 10 archive(s), not signed
```

It compiles every driver and app in the repository for your machine and
packs the device packages into `./store`.

## Serve it

```bash
iot_engine/iot_engine store serve
```

```
Store store on http://127.0.0.1:8791  (publishing is off (no -token))
```

Open http://localhost:8791 to browse it, with search and a type filter.
Leave it running and use another terminal for the rest.

## Find and install

```bash
iot_engine/iot_engine store search
```

```
coap-driver                  0.1.0      driver     Talk to constrained devices over CoAP (UDP) - get, post, put, delete, and observe a resource for changes.
edge-manager                 0.1.0      app        One page over many agents - which are reachable, which devices are down, which jobs fail - with a reload button per tenant.
kafka-driver                 0.1.0      driver     Produce device data to Apache Kafka topics, and consume topics to drive jobs.
lasair-counter               1.0.0      device     Particle counter over Modbus TCP - device info, sampling control and raw register access. Brings a simulator, so it runs without hardware.
metone-6000                  1.0.0      device     MET ONE 6000 series remote air particle counter over Modbus TCP or RTU - identity, live and buffered samples, alarms, sampling control. Brings a simulator, so it runs without hardware. Not yet checked on a real counter.
mqtt-driver                  1.0.0      driver     Publish to and subscribe from MQTT brokers. Also the way to reach Zigbee, Z-Wave and LoRaWAN devices, through their MQTT gateways.
opcua-driver                 0.1.0      driver     Read, write and subscribe to nodes on OPC UA servers - the common language of modern industrial equipment. This version connects without message security.
sics-balance                 1.0.0      device     Laboratory balance speaking the SICS command set over TCP - weight, identification, display text. Brings a simulator, so it runs without hardware.
snmp-driver                  1.0.0      driver     Read and set values on network equipment, UPSs, printers and sensors over SNMP (v1, v2c, v3).
websocket-driver             1.0.0      driver     Talk to devices and gateways that speak WebSocket - send, request and reply, or listen to everything they push.
```

Narrow it down with a word, a type, or both:

```bash
iot_engine/iot_engine store search -type device balance
```

A **driver** goes into `installed/drivers`, where the agent looks for
drivers by default:

```bash
iot_engine/iot_engine store install mqtt-driver
```

```
Installed mqtt-driver 1.0.0 (driver) into installed/drivers/mqtt-driver
note: this store's index was not checked against a key (-key). Only install programs from a store you trust.
```

A **device package** is manifests, and goes into a manifest folder: a new
one here.

```bash
iot_engine/iot_engine store install -into my-site lasair-counter
```

```
Installed lasair-counter 1.0.0 (device) into my-site/devices/lasair-counter, my-site/workloads/lasair-counter, my-site/services/lasair-counter, my-site/simulators/lasair-counter
```

Run it; the package brings a simulator of its device:

```bash
iot_engine/iot_engine -dir my-site
```

```bash
curl http://localhost:8790/lasair/sample-data
```

```json
{"device":"lasair-01","output":{"deviceInfo":{"calibrationdate":"2025-11-14","flowrate":283,"locationname":"Clean room A","productname":"Lasair III 310C","serialnumber":"SN12345"}}}
```

What is installed, and removing it again:

```bash
iot_engine/iot_engine store list -into my-site
```

```bash
iot_engine/iot_engine store uninstall -into my-site lasair-counter
```

```
Removed lasair-counter. Restart the agent, or reload the tenant, for it to take effect.
```

The store only replaces or removes folders it installed itself. If a folder
of the same name is already there and did not come from the store, the
install is refused and nothing is touched.

## Sign it

A driver is a program that runs with the agent's rights, so it matters
where it comes from. Sign your store, and give your users the public key:

```bash
iot_engine/iot_engine store keygen
```

```
Private key written to store-signing.key - keep it secret; use it with -signing-key.
Public key, to give to your users (store install -key ...):

    <public key>
```

Stop the store server and start it with the key; it signs the index:

```bash
iot_engine/iot_engine store serve -signing-key store-signing.key
```

Users install with the public key:

```bash
iot_engine/iot_engine store install -key "<public key>" mqtt-driver
```

```
Installed mqtt-driver 1.0.0 (driver) into installed/drivers/mqtt-driver
```

With a key, the index must be signed by it, and every archive must match
the checksum in the index. Anything else is refused:

```
error: the store's index is not signed by the given key; refusing to use it
```

Set `IOT_STORE_KEY` to avoid repeating `-key`.

## Publish to it

Make something to publish - here a generated device package:

```bash
iot_engine/iot_engine new device -dir /tmp thermo
```

```bash
iot_engine/iot_engine package build -o /tmp/out /tmp/thermo
```

```
/tmp/out/thermo-0.1.0.tar.gz
sha256 4793acad15da15244fa8611fad8fe51f46f17d6d7f3dc1a4a61360ff73d7f182
```

Start the store with a publish token, then upload:

```bash
IOT_STORE_TOKEN=choose-one iot_engine/iot_engine store serve -signing-key store-signing.key
```

```bash
IOT_STORE_TOKEN=choose-one iot_engine/iot_engine store publish /tmp/out/thermo-0.1.0.tar.gz
```

```json
{"message":"published thermo 0.1.0"}
```

A published version never changes. Publishing it again is refused:

```
error: the store answered 409 Conflict: {"message":"thermo 0.1.0 is already published; publish a new version instead"}
```

Without the server you can also copy archives into `store/packages/` and
run `iot_engine/iot_engine store index`. The folder can then be hosted by
any static web server.

Reference: [docs/store.md](../../docs/store.md).

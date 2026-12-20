# Protocols

Every protocol has a **driver**. A Device names its protocol; a workload
addresses it with `apiVersion: <protocol>.iot.phz/v1` and one of its kinds.

| Protocol | Where it comes from | Typical devices |
|---|---|---|
| [`modbus`](#modbus) | built in | PLCs, meters, counters, drives - over TCP or a serial line |
| [`telnet`](#telnet-and-serial) | built in | anything with a text prompt on a TCP port |
| [`serial`](#telnet-and-serial) | built in | balances, scales, lab instruments on RS-232 / USB serial |
| [`scpi`](#scpi) | built in | test and measurement instruments |
| [`http`](#http) | built in | REST devices, gateways, webhooks |
| [`database`](#database) | built in | PostgreSQL, MySQL / MariaDB, SQLite |
| [`mqtt`](#mqtt) | plugin `mqtt-driver` | brokers; Zigbee, Z-Wave and LoRaWAN through their MQTT gateways |
| [`snmp`](#snmp) | plugin `snmp-driver` | network gear, UPSs, printers, environmental sensors |
| [`websocket`](#websocket) | plugin `websocket-driver` | devices and gateways that push over WebSocket |
| [`opcua`](#opcua) | plugin `opcua-driver` | modern PLCs and machines |
| [`coap`](#coap) | plugin `coap-driver` | constrained, battery-powered devices |
| [`kafka`](#kafka) | plugin `kafka-driver` | Apache Kafka clusters, as a destination or a source |

Install a plugin driver with `iot_engine store install <name>` (see
[store.md](store.md)). To add a protocol of your own, see [sdk.md](sdk.md).

All drivers connect on first use, reconnect after a failure, and refuse
option names they do not know - a typo stops the agent at startup instead
of being silently ignored. Durations are written like `5s` or `250ms`.

## modbus

Device `address`: `host:port`, or the serial port for the serial transports.

| Option | Default | |
|---|---|---|
| `transport` | `tcp` | `tcp`, `rtu-over-tcp`, `ascii-over-tcp` (address is host:port); `rtu`, `ascii` (address is the port, e.g. `/dev/ttyUSB0`) |
| `slaveId` | `1` | unit id, 0-255 |
| `timeout` | `5s` | connect and read |
| `idleTimeout` | `60s` | close the link after this long without traffic |
| `baudRate`, `dataBits`, `parity`, `stopBits` | `19200`, `8`, `E`, `1` | serial line; parity is `none`, `even` or `odd` (`N`, `E`, `O` also work) |

| Kind | Spec | Returns |
|---|---|---|
| `ReadCoil`, `ReadDiscreteInput` | `start`, `quantity` | `true`/`false`, or a list |
| `ReadInputRegister`, `ReadHoldingRegister` | `start`, `quantity`, `type`, `byteOrder` | depends on `type` |
| `WriteCoil` | `start`, `data` (`true`/`false` or `1`/`0`) | the value written |
| `WriteCoils` | `start`, `data` (a list of on/off values) | how many were written |
| `WriteRegister` | `start`, `data` (a number; fractions are cut off) | the value written |
| `WriteRegisters` | `start`, `data` (a number, a list, or text), `type`, `byteOrder` | how many registers were written |

Register `type`: `string` (text without trailing NULs; the default for
reads), `raw` (list of 16-bit numbers), `number` (up to 4 registers as one
unsigned number), `uint16` (the default for `WriteRegisters`), `int16`,
`uint32`, `int32`, `float32`, `uint64`, `int64`, `float64`. When `quantity`
covers several values of a sized type you get a list.

`byteOrder`: `ABCD` (default, big endian), `CDAB` (word swap), `BADC` (byte
swap), `DCBA` (little endian).

Reusable steps for Actions and `render` are in
`iot_engine/spec/protocols/modbus.yaml`.

## telnet and serial

The same conversation - one line out, one reply back - over a TCP socket
(`telnet`) or a serial port (`serial`). The kinds and spec are identical, so
a workload moves between the two by changing its `apiVersion`.

Device `address`: `host:port` for telnet; the port (`/dev/ttyUSB0`, `COM3`)
for serial.

| Option | Default | |
|---|---|---|
| `timeout` | `5s` | connect and reply |
| `terminator` | `"\r\n"` | line ending for commands and replies |
| `settle` | `50ms` | how long the line must stay quiet after a complete line before the reply counts as finished; this lets multi-line replies through |
| `onConnect` | | a command sent right after connecting, e.g. a reset; its reply is discarded |
| `baudRate`, `dataBits`, `parity`, `stopBits` | `9600`, `8`, `N`, `1` | serial only |

| Kind | Spec | Returns |
|---|---|---|
| `Read` | `command.value` | the device's reply |
| `Write` | `command.value` | nothing; it does not wait for a reply |

A command is one line; line breaks in it are refused.

## scpi

SCPI over a raw TCP socket (usually port 5025). Device `address`:
`host:port`. Options: `timeout`, `terminator` (default `"\n"`), `settle`,
`onConnect`, as for telnet.

| Kind | Spec | Returns |
|---|---|---|
| `Query` | `command` (ends in `?`) | the instrument's answer |
| `Command` | `command` | nothing |

## http

Device `address`: `host:port`.

| Option | Default | |
|---|---|---|
| `scheme` | `http` | or `https` |
| `basePath` | | prefix for every path, e.g. `/api/v2` |
| `headers` | | sent with every request |
| `token` | | sent as `Authorization: Bearer <token>`; take it from a Secret |
| `username`, `password` | | HTTP basic authentication |
| `timeout` | `10s` | for the whole request |

Kinds `Get`, `Post`, `Put`, `Patch`, `Delete`, all with the same spec:

| Spec | |
|---|---|
| `path` | below `basePath`, starting with `/` (required) |
| `query` | query string parameters |
| `headers` | extra headers for this request |
| `body` | maps and lists are sent as JSON, text as it is |

Returns the response body, parsed when it is JSON. A 404 from the device
becomes a 404 from the agent; any other non-2xx answer is a device error.
The host always comes from the Device, and redirects are not followed.

An `http` Device is also the simplest sink for a Job: a webhook.

## database

Exposes tables as REST resources. Device `address`: `host:port`, or the
file for SQLite.

| Option | Default | |
|---|---|---|
| `dialect` | `postgres` | `postgres`, `mysql` (also MariaDB) or `sqlite` |
| `name` | | database name (required, except for SQLite) |
| `user`, `password` | | take the password from a Secret |
| `sslmode` | `disable` | PostgreSQL only |
| `timeout` | `5s` | connect |

| Kind | What it does |
|---|---|
| `CreateAPI` | inserts the JSON body as a row and returns the row |
| `ReadAPI` | lists rows (`?page=`, `?limit=`, `?orderBy=name` or `-name`); with the lookup parameter (`?id=7`) returns one row |
| `UpdateAPI` | updates the row named by the lookup parameter with the JSON body |
| `DeleteAPI` | deletes the row named by the lookup parameter |
| `CrudAPI` | all four: GET reads, POST creates, PUT / PATCH update, DELETE deletes |

Spec: `table` (required), `lookup` (default `id`), `orderBy`, `limit`
(default page size, 20). Column names from a request are never trusted:
they must be plain identifiers and are quoted.

## mqtt

Plugin: `mqtt-driver`. The Device is the broker; `address`: `host:port`.

| Option | Default | |
|---|---|---|
| `scheme` | `tcp` | `tcp`, `ssl`, `ws` or `wss` |
| `clientId` | `iot-agent-<device name>` | must be unique on the broker |
| `username`, `password` | | take the password from a Secret |
| `keepAlive` | `30s` | |
| `timeout` | `10s` | connecting, and each publish |

| Kind | Spec | |
|---|---|---|
| `Publish` | `topic`, `payload`, `qos` (0-2), `retain` | a map or list is sent as JSON, text as it is |
| `Subscribe` | `topic` (wildcards `+` and `#` allowed), `qos` | a **stream**: each message is `{topic, payload, qos, retained}`; the payload is parsed when it is JSON |

A broker allows one connection per client id. To publish and subscribe on
the same broker from one agent, declare two Devices with different
`clientId`s.

**Zigbee, Z-Wave, LoRaWAN, BLE sensors:** these radios are reached through
a gateway that already speaks MQTT (zigbee2mqtt, Z-Wave JS UI, ChirpStack,
The Things Stack, and so on). Declare the gateway's broker as an `mqtt`
Device, subscribe to its topics with a Job, and publish to its command
topics from workloads.

## snmp

Plugin: `snmp-driver`. Device `address`: `host:port` (the usual port is 161).

| Option | Default | |
|---|---|---|
| `version` | `2c` | `1`, `2c` or `3` |
| `community` | `public` | v1 / v2c; take it from a Secret |
| `timeout` | `3s` | per request |
| `retries` | `1` | |
| `username`, `authProtocol`, `authPassword`, `privProtocol`, `privPassword` | | v3; auth is `MD5`, `SHA`, `SHA256` or `SHA512`, privacy is `DES`, `AES` or `AES256` |

| Kind | Spec | Returns |
|---|---|---|
| `Get` | `oid`, or `oids: [...]` | one value, or a map of oid to value |
| `Walk` | `oid` | every value below it, as a list of `{oid, value}` |
| `Set` | `oid`, `type`, `value` | the value written |

`type` for `Set`: `integer`, `string`, `oid`, `ipaddress`, `counter32`,
`gauge32`, `timeticks`.

## websocket

Plugin: `websocket-driver`. Device `address`: `host:port`.

| Option | Default | |
|---|---|---|
| `scheme` | `ws` | or `wss` |
| `path` | `/` | |
| `headers` | | sent when connecting |
| `token` | | sent as `Authorization: Bearer <token>` |
| `timeout` | `10s` | connecting, sending, and waiting for a reply |

| Kind | Spec | |
|---|---|---|
| `Send` | `message` | sends and does not wait |
| `Request` | `message` | sends, and answers with the next message the device sends |
| `Listen` | | a **stream**: every message the device sends, as `{message}` |

A message that is a map or list is sent as JSON; received messages are
parsed when they are JSON.

## opcua

Plugin: `opcua-driver`. Device `address`: `host:port` (the usual port is 4840).

| Option | Default | |
|---|---|---|
| `path` | | endpoint path after the port, e.g. `/server` |
| `username`, `password` | anonymous | take the password from a Secret |
| `timeout` | `10s` | connecting, and each request |

This version connects with security policy `None`: messages are neither
signed nor encrypted. Use it on a trusted network.

| Kind | Spec | |
|---|---|---|
| `ReadNode` | `node`, or `nodes: [...]` | one value, or a map of node to value |
| `WriteNode` | `node`, `value`, `type` | `type` is optional: left out, the node's current type is used. One of `boolean`, `sbyte`, `byte`, `int16`, `uint16`, `int32`, `uint32`, `int64`, `uint64`, `float`, `double`, `string` |
| `Subscribe` | `node` or `nodes`, `interval` (default `1s`) | a **stream**: `{node, value, sourceTimestamp}` for every change; the first message is the current value |

Nodes are written as OPC UA node ids: `ns=2;s=Line1.Temperature`,
`ns=3;i=1001`. Calling methods is not supported yet.

## coap

Plugin: `coap-driver`. CoAP over UDP, without DTLS. Device `address`:
`host:port` (the usual port is 5683). Option: `timeout` (default `5s`).

| Kind | Spec | |
|---|---|---|
| `Get`, `Delete` | `path` | |
| `Post`, `Put` | `path`, `payload` | a map or list is sent as JSON, text as it is |
| `Observe` | `path` | a **stream**: `{path, payload}` each time the resource changes; the first message is the current value |

A 4.04 from the device becomes a 404 from the agent; other 4.xx answers are
reported as a call that cannot be done (422).

## kafka

Plugin: `kafka-driver`. Device `address`: `host:port` of one broker; the
client finds the others.

| Option | Default | |
|---|---|---|
| `brokers` | | more `host:port` brokers to try first, as a list |
| `clientId` | `iot-agent-<device name>` | |
| `username`, `password` | | SASL/PLAIN; take the password from a Secret |
| `tls` | `false` | |
| `timeout` | `10s` | producing |

| Kind | Spec | |
|---|---|---|
| `Produce` | `topic`, `value`, `key`, `headers` | returns `{partition, offset}`; records with the same key keep their order |
| `Consume` | `topic`, `group`, `startFrom` | a **stream**: `{topic, partition, offset, key, value, timestamp}` |

With a `group`, Kafka remembers how far the group has read, and several
agents in one group share the work. Without one, reading starts at
`startFrom` - `latest` (the default) or `earliest` - every time.

# 12 - OPC UA

Read and write nodes on an OPC UA server, and react to every change of a
value.

## What you need

This example uses a plugin driver. Install it once ([examples/store](../store/) explains the store):

```bash
scripts/build-store.sh
```

```bash
iot_engine/iot_engine store serve
```

and, in another terminal:

```bash
iot_engine/iot_engine store install opcua-driver
```

An OPC UA server. The folder has a small one:

```bash
pip install asyncua
```

```bash
python3 examples/12-opcua/server.py
```

```
temperature node: ns=2;i=2
setpoint node:    ns=2;i=3
```

It changes the temperature every two seconds. For your own server, put its
address, endpoint path and node ids into `values/values.yaml`.

## Run it

```bash
IOT_ADMIN_TOKEN=demo iot_engine/iot_engine -dir examples/12-opcua
```

## Read and write

```bash
curl http://localhost:8790/press/values
```

```json
{"device":"press-01","output":{"ns=2;i=2":21.5,"ns=2;i=3":20}}
```

```bash
curl -X POST http://localhost:8790/press/setpoint -d '{"celsius": 180}'
```

```json
{"device":"press-01","output":180}
```

```bash
curl http://localhost:8790/press/values
```

```json
{"device":"press-01","output":{"ns=2;i=2":21.5,"ns=2;i=3":180}}
```

`workloads/setpoint.yaml` gives no `type`: the driver asks the node what
type it holds and converts the value. The declared input range still
applies:

```bash
curl -X POST http://localhost:8790/press/setpoint -d '{"celsius": 999}'
```

```json
{"error":{"message":"invalid input","details":["data.celsius: Must be less than or equal to 250"]}}
```

## React to changes

`workloads/watch.yaml` subscribes to the temperature node, and
`jobs/watch.yaml` posts every change to a collector (simulated here).
After a few seconds:

```bash
curl -s -H 'Authorization: Bearer demo' http://localhost:8790/-/status
```

```json
[{"name": "forward-temperature-changes", "trigger": "subscribe press-watch", "runs": 3, "failures": 0}]
```

Each message is `{node, value, sourceTimestamp}`.

## Limits of this version

The driver connects with security policy `None`: messages are neither
signed nor encrypted, so use it on a trusted network. Method calls are not
supported. See [docs/status.md](../../docs/status.md).

Reference: [docs/protocols.md](../../docs/protocols.md#opcua).

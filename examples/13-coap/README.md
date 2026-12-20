# 13 - CoAP

CoAP is HTTP's small sibling for constrained devices, over UDP.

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
iot_engine/iot_engine store install coap-driver
```

A CoAP device. To try it with libcoap's example server (package
`libcoap3-bin` on Debian and Ubuntu):

```bash
coap-server-notls -A 127.0.0.1 -p 5683
```

For your own device, change `coapDevice` in `values/values.yaml`.

## Run it

```bash
iot_engine/iot_engine -dir examples/13-coap
```

## Call it

The example server has a clock at `/time`, which is this example's
default path:

```bash
curl http://localhost:8790/coap/resource
```

```json
{"device":"sensor-01","output":"Dec 20 16:29:16"}
```

Another resource, by path:

```bash
curl 'http://localhost:8790/coap/resource?path=/nothing-here'
```

```json
{"error":{"message":"the device has no resource /nothing-here"}}
```

CoAP's 4.04 becomes HTTP's 404. Write a resource, then read it back:

```bash
curl -X PUT http://localhost:8790/coap/resource -d '{"path": "/example_data", "value": "hello from the agent"}'
```

```json
{"device":"sensor-01","output":null}
```

```bash
curl 'http://localhost:8790/coap/resource?path=/example_data'
```

```json
{"device":"sensor-01","output":"hello from the agent"}
```

## Observing a resource

CoAP devices can push changes. `Observe` is a stream kind, used as the
trigger of a Job in the same way as the MQTT subscription in
[10-mqtt](../10-mqtt/):

```yaml
apiVersion: coap.iot.phz/v1
kind: Observe
metadata:
  name: watch-temperature
  labels: {app: sensor, action: watch}
spec:
  path: /temperature
```

Each message is `{path, payload}`.

This driver speaks plain CoAP over UDP, without DTLS.
Reference: [docs/protocols.md](../../docs/protocols.md#coap).

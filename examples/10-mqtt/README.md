# 10 - MQTT, in both directions

A thermostat (simulated) and an MQTT broker (real):

- every five seconds a Job reads the temperature and **publishes** it;
- another Job is **subscribed** to a topic and applies every setpoint that
  arrives to the thermostat.

```
device --> Job "publish-temperature" --> home/thermostat-01/temperature
device <-- Job "apply-setpoints"     <-- home/+/setpoint
```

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
iot_engine/iot_engine store install mqtt-driver
```

A broker. With mosquitto installed:

```bash
mosquitto -p 1883
```

To use another broker, change `mqttBroker` in `values/values.yaml`.

## Run it

```bash
IOT_ADMIN_TOKEN=demo iot_engine/iot_engine -dir examples/10-mqtt
```

## Watch the broker

In another terminal:

```bash
mosquitto_sub -h 127.0.0.1 -t 'home/#' -v
```

Every five seconds:

```
home/thermostat-01/temperature {"celsius":21.5}
```

## Publish from a request

```bash
curl -X POST http://localhost:8790/mqtt/publish -d '{"topic": "home/hall/note", "message": {"text": "hello"}}'
```

```json
{"device":"broker-out","output":null}
```

The subscriber shows:

```
home/hall/note {"text":"hello"}
```

## Drive the device from the broker

```bash
mosquitto_pub -h 127.0.0.1 -t home/thermostat-01/setpoint -m '{"celsius": 23}'
```

The `apply-setpoints` Job receives the message and sends `SET 23` to the
thermostat. The status shows both Jobs at work:

```bash
curl -s -H 'Authorization: Bearer demo' http://localhost:8790/-/status
```

```json
[
  {"name": "publish-temperature", "trigger": "every 5s", "runs": 1, "failures": 0},
  {"name": "apply-setpoints", "trigger": "subscribe listen-setpoint", "runs": 1, "failures": 0}
]
```

## How a message reaches a workload

`workloads/listen.yaml` is a *stream* kind: instead of answering once it
delivers a message whenever one arrives. The Job hands each message to the
next workload as `.Data.output`:

```yaml
# workloads/apply-setpoint.yaml
    value: {{ printf "SET %v" .Data.output.payload.celsius | toJson }}
```

For MQTT a message is `{topic, payload, qos, retained}`, and the payload
is parsed when it is JSON.

## Good to know

- A broker allows one connection per client id, which is why the broker is
  declared twice in `devices/all.yaml`, with two ids.
- If the broker goes away, the subscription is set up again by itself, with
  a growing pause between attempts.
- **Zigbee, Z-Wave, LoRaWAN.** Their gateways (zigbee2mqtt, Z-Wave JS UI,
  ChirpStack) publish to MQTT. Point `mqttBroker` at the gateway's broker
  and change the topics: the pattern in this example is all it takes.

Reference: [docs/protocols.md](../../docs/protocols.md#mqtt).

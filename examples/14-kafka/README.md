# 14 - Kafka

Send device readings into a Kafka topic, and consume a topic to drive
something else.

> This example has **not been run**: it needs a Kafka broker, and none was
> available when this page was written. Its manifests load and validate,
> and the driver itself is tested against a simulated cluster. Treat the
> steps below as the intended procedure.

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
iot_engine/iot_engine store install kafka-driver
```

A Kafka broker. With Docker:

```bash
docker run --rm -p 9092:9092 apache/kafka:latest
```

For your own cluster, change `kafkaBroker` in `values/values.yaml`. Add
`username`, `password` and `tls: true` to the `cluster` Device's
options if it needs them.

## Run it

```bash
IOT_ADMIN_TOKEN=demo iot_engine/iot_engine -dir examples/14-kafka
```

## What happens

```
tank-north, tank-south --> Job "levels-to-kafka" --> topic tank-levels
topic tank-levels --> Job "kafka-to-collector" --> collector (HTTP)
```

- Every five seconds each tank's level is produced to `tank-levels`, with
  the tank's name as the key, so one tank's readings stay in order.
- A second Job consumes the topic in the group `iot-agent-example` and
  posts each record's value to the collector.

Check both Jobs in the dashboard (http://localhost:8790/-/ui, token
`demo`) or with:

```bash
curl -s -H 'Authorization: Bearer demo' http://localhost:8790/-/status
```

A consumed record arrives in a workload as `.Data.output`, with
`topic`, `partition`, `offset`, `key`, `value` and `timestamp`.

Reference: [docs/protocols.md](../../docs/protocols.md#kafka).

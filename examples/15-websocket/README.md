# 15 - WebSocket

Some devices and gateways keep a WebSocket open and talk JSON over it.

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
iot_engine/iot_engine store install websocket-driver
```

A WebSocket device. The folder has a small one:

```bash
pip install websockets
```

```bash
python3 examples/15-websocket/server.py
```

It answers questions, and pushes a `motion` event every three seconds.

## Run it

```bash
iot_engine/iot_engine -dir examples/15-websocket
```

## Ask and get an answer

`workloads/ask.yaml` is a `Request`: it sends a message and answers with
the next message the device sends.

```bash
curl http://localhost:8790/hub/ask
```

```json
{"device":"hub-01","output":{"temperature":21.5,"unit":"C"}}
```

```bash
curl 'http://localhost:8790/hub/ask?what=version'
```

```json
{"device":"hub-01","output":{"version":"3.2.0"}}
```

```bash
curl 'http://localhost:8790/hub/ask?what=weather'
```

```json
{"error":{"message":"invalid input","details":["params.what: what must be one of the following: \"temperature\", \"version\""]}}
```

## One thing to watch for

`Request` takes the *next* message as the answer. This server also pushes
events on its own, so now and then a `motion` event arrives first and is
returned as the answer. With a device that mixes replies and events on one
socket, either give it a separate Device for listening, or match replies
to requests in your own protocol.

## The other kinds

| Kind | |
|---|---|
| `Send` | sends a message and does not wait |
| `Listen` | a stream: every message the device sends, as `{message}`; use it as the trigger of a Job, as in [10-mqtt](../10-mqtt/) |

Reference: [docs/protocols.md](../../docs/protocols.md#websocket).

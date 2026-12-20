# Plugin wire format, version 1

A plugin is a program the agent starts. They talk over the program's
standard input and output. This page is for writing an SDK in another
language; the Go and Python SDKs implement it.

- Every message is one JSON object on one line, ended by `\n`. UTF-8.
- The agent sends **requests** on the plugin's stdin:
  `{"id": 7, "method": "execute", "params": {...}}`
- The plugin answers each on stdout with a **response** carrying the same id:
  `{"id": 7, "result": {...}}` or `{"id": 7, "error": {...}}`
- The plugin may send **notifications** (no id) at any time:
  `{"method": "message", "params": {...}}`
- Requests may overlap: answer each when it is done, in any order.
- Standard error is free: the agent copies it into its log, line by line.
- When the agent closes stdin, the plugin must close its devices and exit.
- The plugin runs in the package's folder with a minimal environment
  (`PATH`, `HOME`, `TMPDIR`, `LANG`, `SSL_CERT_FILE`, `SSL_CERT_DIR`, and
  `IOT_PLUGIN=<package name>`).

## Errors

```json
{"kind": "device", "message": "connection refused", "timeout": false}
```

| `kind` | Meaning | HTTP status |
|---|---|---|
| `device` | the device is unreachable or failed | 502, or 504 with `"timeout": true` |
| `call` | the call cannot be carried out as asked | 422 |
| `notFound` | the thing addressed does not exist | 404 |
| `internal` | anything else | 500 |

## Driver methods

### describe

The first request. No params.

```json
{"protocolVersion": 1, "protocol": "widget", "kinds": [
  {"name": "Read", "description": "...", "spec": {"required": ["key"], "properties": {"key": {"type": "string"}}}},
  {"name": "Watch", "stream": true}
]}
```

`spec` is the JSON Schema (draft 7) of the kind's spec; omit it to accept
anything. `stream` marks a kind used with `subscribe` instead of `execute`.
The agent refuses a plugin whose `protocolVersion` it does not speak.

### open

```json
{"device": {"name": "w-01", "labels": {"site": "a"}, "protocol": "widget", "address": "10.0.0.7:9000", "options": {"timeout": "5s"}}}
```

Check the settings and answer `{"conn": 1}` - a number of your choosing that
names this session in later requests. Do not connect to the device here.
An error refuses the device; the agent reports it when it loads the
manifests.

After a plugin restarts, the agent sends `open` again for each device
before using it.

### execute

```json
{"conn": 1, "call": {"kind": "Read", "spec": {"key": "speed"},
                     "method": "GET", "params": {"unit": "rpm"}, "data": {}}}
```

`spec` is already validated against the kind's schema. `method`, `params`
and `data` describe the request that led to the call; most drivers ignore
them. Answer `{"output": <any JSON value>}`.

The agent never sends two `execute` requests for the same `conn` at once.

### subscribe

```json
{"conn": 1, "stream": 12, "call": {"kind": "Watch", "spec": {}}}
```

`stream` is chosen by the agent. Answer `{}` once the subscription is set
up, then send a notification per message:

```json
{"method": "message", "params": {"stream": 12, "message": {"value": 3}}}
```

When the stream ends - because of `unsubscribe`, or because it broke -
send:

```json
{"method": "streamEnded", "params": {"stream": 12, "error": {"kind": "device", "message": "..."}}}
```

Leave `error` out when it ended because it was asked to. After an error the
agent subscribes again later.

### unsubscribe

`{"stream": 12}` - stop that stream. Answer `{}`.

### close

`{"conn": 1}` - release the session. Answer `{}`.

## Simulator programs

A simulator program is simpler. The agent starts it once per Simulator
manifest and sends one line:

```json
{"listen": "127.0.0.1:0", "config": {"replies": {"PING": "PONG"}}}
```

The program starts listening and answers with one line:

```json
{"address": "127.0.0.1:41873"}
```

or `{"error": "..."}` and exits. It then serves until the agent closes its
stdin, and exits.

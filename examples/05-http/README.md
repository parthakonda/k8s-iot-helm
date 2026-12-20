# 05 - HTTP devices and Secrets

Many newer devices and gateways have a REST API. The `http` driver calls
them; here against a simulated gateway.

```
simulators/gateway.yaml   the pretend gateway and its routes
secrets/gateway.yaml      the gateway's API token
devices/gateway.yaml      address, base path, token, a header for every request
workloads/*.yaml          status (GET), version (GET), relay (POST)
```

## Run it

```bash
iot_engine/iot_engine -dir examples/05-http
```

## Call it

A JSON answer comes back parsed:

```bash
curl http://localhost:8790/gateway/status
```

```json
{"device":"gateway-01","output":{"relays":[false,true],"state":"idle","uptimeSeconds":86400}}
```

Text stays text:

```bash
curl http://localhost:8790/gateway/version
```

```json
{"device":"gateway-01","output":"2.4.1"}
```

A map in the workload's `body` is sent as JSON:

```bash
curl -X POST http://localhost:8790/gateway/relay -d '{"on": true}'
```

```json
{"device":"gateway-01","output":{"accepted":true,"relay":1}}
```

```bash
curl -X POST http://localhost:8790/gateway/relay -d '{"on": "yes"}'
```

```json
{"error":{"message":"invalid input","details":["data.on: Invalid type. Expected: boolean, given: string"]}}
```

## Secrets

The token is not written in the Device. It lives in a Secret and is put in
when the agent starts:

```yaml
# devices/gateway.yaml
    token: {{ .Secret.gateway.token | quote }}
```

It is sent to the gateway as `Authorization: Bearer ...` and never appears
in responses, the status API or the dashboard.

## Good to know

- The host always comes from the Device. A request cannot make the agent
  call another address, and redirects are not followed.
- A 404 from the device becomes a 404 from the agent. Any other failure
  status becomes a 502.
- An `http` Device is also the simplest destination for a Job: a webhook.
  See [03-jobs](../03-jobs/).

Reference: [docs/protocols.md](../../docs/protocols.md#http). Next: [06-scpi](../06-scpi/).

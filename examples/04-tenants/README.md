# 04 - Tenants

Two customers on one agent. Each has a folder of its own, and neither can
see the other.

```
tenants/
  acme/
    tenant.yaml        who the tenant is, and the hash of its API key
    simulators/  devices/  workloads/  services/
  globex/
    tenant.yaml
    simulators/  devices/  workloads/  services/
```

Both have the same route, `/thermostat/identify`, on different devices.

The API keys in this example are `acme-demo-key` and `globex-demo-key`.
They are published in this page, so they are for trying things only.

## Run it

```bash
IOT_ADMIN_TOKEN=demo iot_engine/iot_engine -tenants examples/04-tenants/tenants
```

## Each tenant has its own routes, under /t/<tenant>/

```bash
curl -H 'Authorization: Bearer acme-demo-key' http://localhost:8790/t/acme/thermostat/identify
```

```json
{"device":"thermostat-01","output":"ACME-THERMO-1"}
```

```bash
curl -H 'Authorization: Bearer globex-demo-key' http://localhost:8790/t/globex/thermostat/identify
```

```json
{"device":"thermostat-01","output":"GLOBEX-THERMO-9"}
```

## A key opens only its own tenant

```bash
curl -H 'Authorization: Bearer acme-demo-key' http://localhost:8790/t/globex/thermostat/identify
```

```json
{"error":{"message":"a valid API key for this tenant is required"}}
```

No key at all gets the same answer (status 401), and so does a tenant that
does not exist, so tenant names cannot be guessed.

The key can also be sent as `X-API-Key`. A tenant can look at its own
status, and only its own:

```bash
curl -H 'X-API-Key: acme-demo-key' http://localhost:8790/t/acme/-/status
```

## Change one tenant while the agent runs

Edit a file under `tenants/acme/`, for example the temperature in
`simulators/thermostat.yaml`, then ask the agent to read that tenant again
(this needs the admin token):

```bash
curl -X POST -H 'Authorization: Bearer demo' http://localhost:8790/-/tenants/acme/reload
```

If the new manifests are not valid, the reload is refused with the reason
and the tenant keeps running as it was. `globex` is not touched either way.

## Add a tenant of your own

```bash
iot_engine/iot_engine tenant create -tenants examples/04-tenants/tenants -display-name "Initech" initech
```

This creates the folder and prints a new API key once. Fill the folder with
manifests, or install a device package into it:

```bash
iot_engine/iot_engine store install -into examples/04-tenants/tenants/initech sics-balance
```

Then restart the agent.

Reference: [docs/tenants.md](../../docs/tenants.md), including what
isolation does and does not cover. Next: [05-http](../05-http/).

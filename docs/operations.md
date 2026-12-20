# Running and monitoring

## Starting the agent

```bash
iot_engine            # one tenant, from ./userspec
```

```bash
iot_engine -dir examples/01-first-device      # one tenant, from another folder
```

```bash
iot_engine -tenants tenants        # one tenant per subfolder
```

| Setting | Default | |
|---|---|---|
| `AppHost`, `AppPort` (environment) | `0.0.0.0`, `8790` | where the agent listens |
| `IOT_ADMIN_TOKEN` or `-admin-token` | generated and printed at start | opens the operator endpoints |
| `-plugins` | `installed/drivers` | folder with installed driver packages |
| `-simulators-any-address` | off | let simulators listen beyond `127.0.0.1` |
| `-schema`, `-bindings` | built in | replace the kinds' schemas / the template blocks |

The agent does not terminate TLS. Put it behind a reverse proxy that does,
or keep it on a private network: API keys and the admin token travel in
request headers.

On `Ctrl+C` or `SIGTERM` the agent finishes open requests, stops jobs,
simulators and plugins, and exits.

`iot_engine validate` (same flags) loads and checks everything and exits
without serving - useful in CI and before a restart.

## Operator endpoints

All under `/-/`. Apart from the health check and the dashboard's own files
they need the admin token: `Authorization: Bearer <token>`.

| Endpoint | |
|---|---|
| `GET /-/healthz` | liveness; `{"status": "ok"}`, or `"degraded"` when a tenant is not loaded. No token. |
| `GET /-/ui/` | the dashboard (asks for the admin token, keeps it for the browser tab); see [screenshots](screenshots.md) |
| `GET /-/status` | everything, as JSON: drivers, plugins, tenants, devices, jobs, simulators |
| `GET /-/metrics` | the same in the Prometheus text format |
| `POST /-/tenants/<t>/reload` | read a tenant's manifests again (see [tenants.md](tenants.md)) |
| `POST /-/tenants/<t>/simulators/<s>/start` or `/stop` | switch a simulator |

With several tenants, each tenant also has, opened by its own API key:

| Endpoint | |
|---|---|
| `GET /t/<t>/-/status` | that tenant's status only |
| `POST /t/<t>/-/simulators/<s>/start` or `/stop` | that tenant's simulators |

## What is monitored

**Devices.** Every call to a device is recorded: number of calls, number of
failures caused by the device, duration of the latest call, and a state:
`unknown` before the first call, then `up` or `down` after the outcome of
the latest one. A bad request does not make a device `down`; only the
device not answering, or answering with a failure, does. A scheduled Job
that reads a device is therefore also its heartbeat.

**Jobs.** Runs, failures, messages dropped, time of the last run and the
last error.

**Plugins.** Whether each driver program is running. A crashed plugin is
restarted on the next call that needs it.

**Tenants.** Whether the manifests are loaded, the last reload error, and
requests answered by HTTP status.

**Simulators.** Running or stopped, and where they listen.

### Metrics

| Metric | Labels | |
|---|---|---|
| `iot_uptime_seconds` | | |
| `iot_plugin_up` | `plugin`, `protocol` | 1 when the program is running |
| `iot_tenant_healthy` | `tenant` | 1 when the manifests are loaded |
| `iot_http_requests_total` | `tenant`, `status` | requests answered |
| `iot_device_up` | `tenant`, `device`, `protocol` | 1 / 0 after the latest call; absent before the first |
| `iot_device_calls_total`, `iot_device_errors_total` | same | |
| `iot_device_last_latency_seconds` | same | |
| `iot_job_runs_total`, `iot_job_failures_total`, `iot_job_dropped_total` | `tenant`, `job` | |
| `iot_simulator_running` | `tenant`, `simulator`, `protocol` | |

A Prometheus scrape job:

```yaml
scrape_configs:
  - job_name: iot-agent
    metrics_path: /-/metrics
    authorization:
      credentials: <admin token>
    static_configs:
      - targets: ["agent-host:8790"]
```

## Responses

A successful call answers `200` with `{"device": ..., "output": ...}`, plus
`"steps"` for an Action. Errors answer
`{"error": {"message": ..., "details": [...]}}`:

| Status | Meaning |
|---|---|
| 400 | The request is wrong: missing or invalid input, or it is unclear which device is meant |
| 401 | Missing or wrong API key / admin token |
| 404 | No such route, device or database row |
| 422 | The call cannot be carried out as asked, e.g. a quantity that does not fit the type |
| 500 | A manifest is at fault: its template failed or rendered something invalid |
| 502 | The device is unreachable or answered with an error |
| 503 | The tenant is not loaded, or the caller gave up while waiting for a busy device |
| 504 | The device did not answer in time |

Every response carries an `X-Request-Id`; the same id is in the agent's log
line for a failed request.

## Many agents: the edge-manager app

`edge-manager` is an app from the store. It polls the status of several
agents and shows them on one page: which agents are unreachable, which
devices are down, which jobs fail, which tenants are not loaded. It can ask
an agent to reload a tenant.

```bash
iot_engine store install edge-manager
```

```bash
cat > agents.json <<'JSON'
[
  {"name": "plant-a", "url": "http://10.0.0.5:8790", "token": "<that agent's admin token>"},
  {"name": "plant-b", "url": "http://10.0.1.5:8790", "token": "<that agent's admin token>"}
]
JSON
chmod 600 agents.json
```

```bash
EDGE_MANAGER_TOKEN=choose-one installed/apps/edge-manager/edge-manager -agents agents.json
```

Open http://localhost:8792 and enter the manager's token. The agents' admin
tokens stay inside the manager and are never sent to the browser.

It is a first version: it watches and reloads. It does not yet push
manifests or packages to agents.

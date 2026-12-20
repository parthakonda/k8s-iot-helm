# 03 - Jobs: work without a request

Two tanks report their level. A Job reads both every five seconds and
sends each reading to a collector, with no HTTP request involved.

```
simulators/all.yaml          two tanks (Modbus) and a collector (HTTP)
devices/all.yaml             tank-north, tank-south, collector
workloads/level.yaml         read a tank's level
workloads/store-reading.yaml post a reading to the collector
jobs/collect.yaml            the Jobs
services/tanks.json          one route, with the tank named in the path
```

## Run it

```bash
IOT_ADMIN_TOKEN=demo iot_engine/iot_engine -dir examples/03-jobs
```

## One workload, several devices

`workloads/level.yaml` matches both tanks, so a request has to say which:

```bash
curl http://localhost:8790/tanks/tank-north/level
```

```json
{"device":"tank-north","output":73}
```

```bash
curl http://localhost:8790/tanks/tank-south/level
```

```json
{"device":"tank-south","output":41}
```

```bash
curl http://localhost:8790/tanks/tank-west/level
```

```json
{"error":{"message":"workload \"tank-level\" has no device named \"tank-west\""}}
```

## The Job

```yaml
kind: Job
metadata:
  name: collect-levels
spec:
  trigger:
    every: 5s
  pipeline:
    - selector: {matchLabels: {app: tank, action: level}}
    - selector: {matchLabels: {app: collector, action: store-reading}}
```

The first step matches two devices and names none, so the Job runs once
per tank. The second step receives the tank's name as `.Data.device` and
the level as `.Data.output`, and posts them.

## Watch it work

Open the dashboard at http://localhost:8790/-/ui and enter the token
`demo`. Or ask the status endpoint; a few seconds after the start:

```bash
curl -s -H 'Authorization: Bearer demo' http://localhost:8790/-/status
```

The interesting part of the answer:

```json
{
  "jobs": [
    {"name": "collect-levels", "trigger": "every 5s", "runs": 2, "failures": 0},
    {"name": "north-every-minute", "trigger": "cron * * * * *", "runs": 0, "failures": 0}
  ],
  "devices": [
    {"name": "tank-north", "state": "up", "calls": 2, "errors": 0},
    {"name": "tank-south", "state": "up", "calls": 2, "errors": 0},
    {"name": "collector", "state": "up", "calls": 2, "errors": 0}
  ]
}
```

The same as Prometheus metrics:

```bash
curl -s -H 'Authorization: Bearer demo' http://localhost:8790/-/metrics | grep -E '^iot_(job_runs|device_up)'
```

```
iot_device_up{tenant="default",device="tank-north",protocol="modbus"} 1
iot_device_up{tenant="default",device="tank-south",protocol="modbus"} 1
iot_device_up{tenant="default",device="collector",protocol="http"} 1
iot_job_runs_total{tenant="default",job="collect-levels"} 2
iot_job_runs_total{tenant="default",job="north-every-minute"} 0
```

## Things to try

- **Break a device.** In the dashboard, press *Stop* next to
  `tank-south-sim`. Within five seconds `tank-south` turns to *down* and
  the job's failures start counting, with the reason. Press *Start*: it
  recovers by itself.
- **A real destination.** Point the `collector` Device at any HTTP endpoint
  that accepts a POST.
- **A schedule.** `north-every-minute` uses `cron: "* * * * *"`. Any
  five-field cron expression works, for example `"0 6 * * 1-5"` for 06:00
  on weekdays.

Jobs can also be triggered by incoming messages; see [10-mqtt](../10-mqtt/).
Reference: [docs/manifests.md](../../docs/manifests.md#jobs-without-an-http-request).
Next: [04-tenants](../04-tenants/).

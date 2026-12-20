# 01 - Your first device

A thermostat that answers text commands over TCP. Four manifests turn it
into an HTTP API:

```
simulators/thermostat.yaml   a pretend thermostat, so this runs without hardware
devices/thermostat.yaml      where the device is and which protocol it speaks
workloads/*.yaml             what the device can do: identify, temperature, setpoint
services/thermostat.json     the routes, each pointing at a workload by label
```

## Run it

```bash
iot_engine/iot_engine -dir examples/01-first-device
```

## Call it

```bash
curl http://localhost:8790/thermostat/identify
```

```json
{"device":"thermostat-01","output":"THERMO-200 v1.4"}
```

```bash
curl http://localhost:8790/thermostat/temperature
```

```json
{"device":"thermostat-01","output":"21.5"}
```

Change the target temperature. The body is checked against the `inputs`
declared in `workloads/setpoint.yaml`, then put into the command:

```bash
curl -X POST http://localhost:8790/thermostat/setpoint -d '{"celsius": 22.5}'
```

```json
{"device":"thermostat-01","output":"OK 22.5"}
```

## Mistakes are caught before they reach the device

A value outside the declared range:

```bash
curl -X POST http://localhost:8790/thermostat/setpoint -d '{"celsius": 99}'
```

```json
{"error":{"message":"invalid input","details":["data.celsius: Must be less than or equal to 30"]}}
```

A missing value:

```bash
curl -X POST http://localhost:8790/thermostat/setpoint
```

```json
{"error":{"message":"invalid input","details":["data: celsius is required"]}}
```

Both answer with status 400. A route that does not exist answers 404.

## How the pieces connect

- `services/thermostat.json` says: `POST /thermostat/setpoint` runs the
  workload with the labels `app: thermostat, action: setpoint`.
- `workloads/setpoint.yaml` carries those labels. Its `deviceSelector` says:
  run on devices labelled `model: thermo-200`.
- `devices/thermostat.yaml` carries that label, and says the device speaks
  `telnet` at the simulator's address.

Nothing refers to a file name or an address directly, so you can add a
second thermostat, or swap the simulator for a real one, by changing one
manifest.

## Things to try

- **A real device.** In `devices/thermostat.yaml` replace the address with
  your device's `host:port`, and delete `simulators/`.
- **A mistake in a manifest.** Change `kind: Read` to `kind: Reed` in a
  workload and start the agent: it refuses to start and names the file and
  the problem.
- **Another command.** Copy `workloads/temperature.yaml`, change the name,
  the `action` label and the command, and add a route for it.

Next: [02-modbus](../02-modbus/). Reference: [docs/manifests.md](../../docs/manifests.md).

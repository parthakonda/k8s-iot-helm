# MET ONE 6000 series particle counter

A device package for the MET ONE 6000 series remote airborne particle
counters (6002, 6003, 6015 and their relatives; Hach, now Beckman Coulter)
that speak **Modbus**: the Ethernet models over Modbus TCP, the RS-485
models over Modbus RTU.

It is manifests only. The Modbus driver is the agent's own; this package
adds the knowledge of the counter: which registers mean what.

> **Checked against a simulator, not against a real counter.** The register
> addresses come from Appendix A of the manufacturer's user manual
> (*Met One 6000 Series Particle Counter*, Hach, edition 2, March 2009).
> The simulator in this package was written from the same appendix, so the
> tests prove that the package does what the manual says, not that a
> counter does. A few details the manual leaves open are listed under
> [Check these on your counter](#check-these-on-your-counter).

## Try it without a counter

From the repository root, after `scripts/build-store.sh`:

```bash
iot_engine/iot_engine store serve
```

In a second terminal:

```bash
iot_engine/iot_engine store install -into my-site metone-6000
```

```bash
iot_engine/iot_engine -dir my-site
```

The agent starts the package's simulator and a device, `metone-01`, that
points at it. In a third terminal:

```bash
curl -s localhost:8790/metone/identity
```

```json
{"device":"metone-01","output":{"calibrationDue":"2027-03-14","firmwareVersion":"1.05","hardwareVersion":"1.00","lastCalibration":"2026-03-14","manufacturer":"HACH ULTRA ANALYTICS","model":"MET ONE 6015","sensorId":"8801","serialNumber":"SIM0001234"}}
```

```bash
curl -s localhost:8790/metone/sample
```

```json
{"device":"metone-01","output":{"alarms":[],"calibrationMillivolts":1250,"counts":{"channel1":3520,"channel2":1210,"channel3":29,"channel4":4},"flowCfm":1,"location":"Filling line 2","relativeHumidityPercent":45.2,"samplePeriod":"00:01:00","sampleVolumeRaw":2830,"sampledAt":"2026-12-20T09:29:00Z","slaveAddress":1,"statusRegister":0,"temperatureCelsius":21.5}}
```

```bash
curl -s -X POST localhost:8790/metone/start
```

```json
{"device":"metone-01","output":"started","steps":[{"name":"Sample control - run","kind":"WriteRegister","output":1}]}
```

```bash
curl -s localhost:8790/metone/status
```

```json
{"device":"metone-01","output":{"bufferedRecords":2,"sampling":true,"state":"count"}}
```

```bash
curl -s -X POST localhost:8790/metone/sampling -d '{"mode":"manual","cycles":5,"samplePeriod":"00:02:30"}'
```

```json
{"device":"metone-01","output":{"written":["mode","cycles","samplePeriod"]},"steps":[{"name":"Sample mode","kind":"WriteRegister","output":2},{"name":"Sample cycles","kind":"WriteRegister","output":5},{"name":"Sample period","kind":"WriteRegisters","output":2}]}
```

```bash
curl -s -X POST localhost:8790/metone/records/next
```

```json
{"device":"metone-01","output":{"buffered":2,"ready":true,"record":{"alarms":["flow","count","channel1Count"],"calibrationMillivolts":1248,"counts":{"channel1":125000,"channel2":8400,"channel3":310,"channel4":12},"flowCfm":0.87,"location":"Filling line 2","relativeHumidityPercent":44.8,"samplePeriod":"00:01:00","sampleVolumeRaw":2830,"sampledAt":"2026-12-20T08:15:30Z","slaveAddress":1,"statusRegister":322,"temperatureCelsius":-5}}}
```

The agent's dashboard (`http://localhost:8790/-/ui`, started with
`IOT_ADMIN_TOKEN` set) shows the counter and its simulator:

![The agent's dashboard with the counter](../../../docs/screenshots/metone-dashboard.png)

More pictures of this package running, including the test run, are in
[docs/screenshots.md](../../../docs/screenshots.md#a-device-package-at-work-the-met-one-6000-particle-counter).

The simulator is a fixed picture: its counts do not grow. It only reacts to
start and stop (the run status changes), to "retrieve a record" and to
"erase the buffer".

## Routes

Every route also exists as `/metone/<device name>/...` for a site with
several counters.

| Route | Does | Registers |
|---|---|---|
| `GET /metone/identity` | manufacturer, model, serial number, sensor id, calibration dates, versions | 0-39 |
| `GET /metone/configuration` | sample mode, cycles, periods, clock, location, count mode, flow units | 100-147 |
| `GET /metone/sample` | the latest sample: counts of the four channels, alarms, flow, temperature, humidity | 300-368 |
| `GET /metone/status` | run state (`delay`, `start`, `stop`, `count`, `hold`) and number of buffered records | 1200, 400 |
| `GET /metone/channels` | number of count bins, their size labels and count alarm limits | 600, 200-207, 617-624 |
| `GET /metone/diagnostics` | supply voltages, laser values, error register | 706-724 |
| `POST /metone/start`, `POST /metone/stop` | sample control: run, stop | 104 |
| `POST /metone/sampling` | any of `mode` (`auto`, `manual`), `cycles` (0-100, 0 = keep sampling), `samplePeriod`, `holdPeriod`, `delayPeriod` (`HH:MM:SS`), `countMode` (`cumulative`, `differential`) | 103, 105-111, 144 |
| `POST /metone/location` | `name`, up to 16 characters | 127-142 |
| `POST /metone/clock` | `time` (for example `2026-12-20T09:30:00Z`); without it, now. The counter keeps UTC | 112-115 |
| `POST /metone/channels/{1-4}/alarm-limit` | `count`: the count alarm limit of one channel | 617-624 |
| `POST /metone/save` | save all settings in the counter | 1103 |
| `POST /metone/records/next` | retrieve the next buffered sample record; `ready: false` when there is none | 400-402, 500-568 |
| `POST /metone/records/erase` | erase the buffered records | 403 |
| `GET /metone/registers?address=&count=&type=&byteOrder=&table=` | registers as they are | any |
| `POST /metone/registers` | `address`, `value`: write one register | any |

The manual says that changing the sampling settings restarts a sample that
is running, and that "save all settings" writes the configuration to the
counter's non-volatile memory. It does not say whether a change survives a
power cycle without it.

Not covered: the write-access password (register 1100), which the manual
lists for the registers it marks as protected; reset and factory defaults
(1101, 1104); the indicator light and analog output registers (148-162);
the Ethernet settings (1300-1310); the FX serial protocol. The raw register
routes reach all of the Modbus ones.

## Use a real counter

Put a values file into the site's `values` folder, for example
`my-site/values/metone.yaml`.

An Ethernet counter (the manual gives 502 as the default port and
169.254.1.2 as the default address):

```yaml
metoneAddress: "192.168.1.50:502"
```

An RS-485 counter on a serial adapter:

```yaml
metoneAddress: /dev/ttyUSB0
metoneTransport: rtu
metoneSlaveId: 3          # the counter's address (its DIP switches, or register 100)
metoneBaudRate: 19200     # the manual does not print the line settings:
metoneParity: none        # set these to match your counter
```

With `metoneAddress` set, the simulator stays switched off.

For more counters, add Device manifests of your own with the label
`model: metone-6000` (copy `devices/metone-6000/metone.yaml`, change the
name and address), and call `/metone/<name>/sample`.

### Settings

| Value | Default | Meaning |
|---|---|---|
| `metoneAddress` | the simulator | `host:port`, or the serial port |
| `metoneTransport` | `tcp` | `tcp`, `rtu`, `rtu-over-tcp` (a serial-to-Ethernet converter) |
| `metoneSlaveId` | `1` | Modbus slave address |
| `metoneTimeout` | `5s` | how long to wait for an answer |
| `metoneBaudRate`, `metoneDataBits`, `metoneParity`, `metoneStopBits` | the driver's: 19200, 8, even, 1 | serial line |
| `metoneReadWith` | `holding` | `holding` reads with Modbus function 3, `input` with function 4 |
| `metoneWordOrder` | `ABCD` | `ABCD`: the high half of a 32-bit value comes first; `CDAB`: the low half |

## Check these on your counter

The manual gives one table of register addresses with a size and a format
for each. It does not say the following, so the package assumes the usual
choice and lets you change or check it. `GET /metone/registers` shows the
raw registers for comparison with the counter's display.

| Assumed | If it is wrong you will see | Change |
|---|---|---|
| Registers are read as holding registers (function 3) | every read fails with "illegal function" or "illegal data address" | `metoneReadWith: input` |
| A 32-bit value has its high half in the first register | counts that are multiples of 65536, or far too large | `metoneWordOrder: CDAB` |
| "Month, day" and "minutes, seconds" share a register as upper byte, lower byte | impossible dates and times | the templates (`regHi`, `regLo`) |
| Alarm bits 0 to 11 follow the order of the manual's Table 16 (calibration, flow, temperature, relative humidity, air velocity, system, count, reserved, channel 1 to 4 count). The bit numbers are unreadable in the copy of the manual this was written from | alarm names that do not match the counter's display | `statusRegister` is always returned as well; the names are in `workloads/sample.yaml` |
| The location name is one 16-bit character per register | a garbled or half-length name | the templates (`regUTF16`, `toUTF16`) |
| External temperature is a signed number of tenths of a degree | wrong temperatures below zero | `workloads/sample.yaml` |

Left as raw numbers, because the manual gives no encoding or unit:

- `sampleVolumeRaw` (registers 307-308).
- the size labels of the channels (200-207, "0.001-999 microns" in four
  bytes): `GET /metone/channels` gives the two registers and both likely
  readings, `asFloat` and `asThousandths`. One of them will match the
  counter's channel sizes.
- `concentrationModeRegister` (143).

Also not stated: whether retrieving a buffered record removes it from the
buffer (under the FX protocol it does), and how long the counter takes to
offer it. `POST /metone/records/next` asks, then looks up to five times,
100 ms apart, for "record ready".

The **MET ONE 3400** series is not covered: its register map was not
available when this was written. If it matches the 6000 series, the label
`model: metone-6000` on a Device is all it takes; check with the raw
register routes first.

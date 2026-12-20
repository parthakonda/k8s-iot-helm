# 02 - Modbus

A pump controller with a register map, simulated in
`simulators/pump.yaml`:

| Registers | Holds |
|---|---|
| input 0-7 | name, as text |
| input 20-21 | flow in l/min, a 32-bit float |
| input 30 | pressure in 1/100 bar |
| holding 100 | speed in rpm |
| coil 0 | running |

## Run it

```bash
iot_engine/iot_engine -dir examples/02-modbus
```

## Several reads, one answer

`workloads/status.yaml` uses `render` to read five things and name them:

```bash
curl http://localhost:8790/pump/status
```

```json
{"device":"pump-a7","output":{"flowLitresPerMinute":12.75,"name":"PUMP-A7","pressureBar":3.45,"running":false,"speedRpm":1500}}
```

The pressure register holds 345; the manifest divides it by 100.

## Typed reads

`workloads/registers.yaml` takes the address, count and type from the query
string:

```bash
curl 'http://localhost:8790/pump/registers?address=20&count=2&type=float32'
```

```json
{"device":"pump-a7","output":12.75}
```

```bash
curl 'http://localhost:8790/pump/registers?address=0&count=8&type=string'
```

```json
{"device":"pump-a7","output":"PUMP-A7"}
```

A count that does not fit the type is refused (status 422), and nothing is
sent to the device:

```bash
curl 'http://localhost:8790/pump/registers?address=20&count=3&type=float32'
```

```json
{"error":{"message":"spec.quantity must be a multiple of 2 for type float32, got 3"}}
```

## Several writes, one call

`workloads/start.yaml` is an `Action`: it sets the speed, then switches the
pump on. The answer lists each step:

```bash
curl -X POST http://localhost:8790/pump/start -d '{"rpm": 1800}'
```

```json
{"device":"pump-a7","output":"started","steps":[{"name":"Set the speed","kind":"WriteRegister","output":1800},{"name":"Switch on","kind":"WriteCoil","output":true}]}
```

```bash
curl http://localhost:8790/pump/status
```

```json
{"device":"pump-a7","output":{"flowLitresPerMinute":12.75,"name":"PUMP-A7","pressureBar":3.45,"running":true,"speedRpm":1800}}
```

Input limits apply to writes too:

```bash
curl -X POST http://localhost:8790/pump/speed -d '{"rpm": 5000}'
```

```json
{"error":{"message":"invalid input","details":["data.rpm: Must be less than or equal to 3000"]}}
```

```bash
curl -X POST http://localhost:8790/pump/stop
```

```json
{"device":"pump-a7","output":false}
```

## Things to try

- **A real Modbus device.** Set the address in `devices/pump.yaml` and the
  `slaveId` your device uses. For a serial line:

  ```yaml
  spec:
    protocol: modbus
    address: /dev/ttyUSB0
    options: {transport: rtu, baudRate: 19200, parity: E, slaveId: 1}
  ```

- **Byte order.** Devices disagree about the order of the two registers of
  a 32-bit value. Add `"byteOrder" "CDAB"` to a `render` call, or
  `byteOrder: CDAB` to a spec, if your numbers look wrong.
- **Write a float.** `WriteRegisters` takes a `type`:
  `{kind: WriteRegisters, spec: {start: 20, data: 12.5, type: float32}}`.

All kinds, types and options: [docs/protocols.md](../../docs/protocols.md#modbus).
Next: [03-jobs](../03-jobs/).

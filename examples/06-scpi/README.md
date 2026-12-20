# 06 - A lab instrument (SCPI)

A bench multimeter that speaks SCPI on a TCP port, simulated here.

## Run it

```bash
iot_engine/iot_engine -dir examples/06-scpi
```

## Call it

```bash
curl http://localhost:8790/dmm/identify
```

```json
{"device":"dmm-01","output":"ACME,DMM-6500,04310001,1.7.12"}
```

`workloads/measure.yaml` sends a configuration command, then two queries,
and answers with numbers instead of the instrument's text
(`+1.23456789E+00`, `+2.50000000E-03`):

```bash
curl http://localhost:8790/dmm/measure
```

```json
{"device":"dmm-01","output":{"milliamps":2.5,"volts":1.23456789},"steps":[{"name":"Select the 10 V range","kind":"Command","output":null}]}
```

## The two kinds

| Kind | Use it for | Returns |
|---|---|---|
| `Query` | commands that end in `?` | the instrument's answer |
| `Command` | everything else | nothing; it does not wait |

## A real instrument

In `devices/multimeter.yaml` set the address to the instrument's
`host:port` (SCPI over a raw socket is usually port 5025) and delete
`simulators/`.

The same commands over a serial cable use the `serial` protocol:
[docs/protocols.md](../../docs/protocols.md#telnet-and-serial).

Next: [07-database](../07-database/).

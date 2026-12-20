# 11 - SNMP

Read values from network equipment, UPSs, printers and sensors.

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
iot_engine/iot_engine store install snmp-driver
```

An SNMP agent to ask. Any device on your network that answers SNMP will do:
put its address and community string into `values/values.yaml`. To try it
on your own machine with net-snmp's `snmpd` (port 161 needs root):

```bash
printf 'agentaddress udp:127.0.0.1:161\nrocommunity public 127.0.0.1\nsysName demo-switch\nsysLocation Rack 4\n' > /tmp/snmpd.conf
sudo snmpd -f -C -c /tmp/snmpd.conf -Lo
```

## Run it

```bash
iot_engine/iot_engine -dir examples/11-snmp
```

## Call it

Three values in one answer, with readable names
(`workloads/system.yaml`):

```bash
curl http://localhost:8790/snmp/system
```

```json
{"device":"agent-01","output":{"description":"Linux vm 6.18.44-fc-v3140 #1 SMP PREEMPT_DYNAMIC @0 x86_64","name":"demo-switch","uptimeTicks":120}}
```

One value by its OID:

```bash
curl 'http://localhost:8790/snmp/get?oid=1.3.6.1.2.1.1.6.0'
```

```json
{"device":"agent-01","output":"Rack 4"}
```

Everything below an OID:

```bash
curl 'http://localhost:8790/snmp/walk?oid=1.3.6.1.2.1.1'
```

The answer is a list of `{oid, value}`; against `snmpd` it has 37 entries,
starting with:

```json
[{"oid": "1.3.6.1.2.1.1.1.0", "value": "Linux vm 6.18.44-fc-v3140 #1 SMP PREEMPT_DYNAMIC @0 x86_64"}, {"oid": "1.3.6.1.2.1.1.2.0", "value": "1.3.6.1.4.1.8072.3.2.10"}, {"oid": "1.3.6.1.2.1.1.3.0", "value": 122}]
```

An OID the device does not have answers 404:

```bash
curl 'http://localhost:8790/snmp/get?oid=1.3.6.1.2.1.99.9.0'
```

```json
{"error":{"message":"the device has no value at 1.3.6.1.2.1.99.9.0"}}
```

## A block of your own

`workloads/system.yaml` ends with a small template block, `SnmpGet`, and
uses it three times through `render`. Blocks can live in the workload that
uses them, as here, or be shared from a folder given to the agent with
`-bindings`.

## SNMP v3

```yaml
  options:
    version: 3
    username: monitor
    authProtocol: SHA
    authPassword: {{ .Secret.snmp.authPassword | quote }}
    privProtocol: AES
    privPassword: {{ .Secret.snmp.privPassword | quote }}
```

These options are checked when the agent starts, but a v3 exchange has not
been tested ([docs/status.md](../../docs/status.md)).

Reference: [docs/protocols.md](../../docs/protocols.md#snmp).

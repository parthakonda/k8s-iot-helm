# Tenants

A tenant is an isolated set of manifests: its own devices, secrets,
workloads, routes, jobs and simulators. One agent can serve many tenants -
customers, sites, teams - that share the drivers and nothing else.

## Single tenant (the default)

Without `-tenants` the agent runs one tenant from the `userspec` folders,
with its routes at the root and no API key. Nothing to set up.

## Several tenants

```bash
iot_engine tenant create -tenants tenants -display-name "Acme Labs" acme
```

```
Created tenant acme in tenants/acme

API key (shown once; only its SHA-256 is stored):

    Zm9v…

Use it as:  curl -H "Authorization: Bearer <key>" http://<agent>/t/acme/...
```

This creates the tenant's folder:

```
tenants/
  acme/
    tenant.yaml      who the tenant is and which keys open it
    devices/  workloads/  services/  jobs/  simulators/
    configmap/  secrets/  values/
```

Fill it with manifests (by hand, or `iot_engine store install -into
tenants/acme <package>`), then run the agent over the whole folder:

```bash
iot_engine -tenants tenants
```

Every tenant's routes live under `/t/<tenant>/`:

```bash
curl -H "Authorization: Bearer <key>" http://localhost:8790/t/acme/lasair/sample-data
```

The key can also be sent as `X-API-Key`.

### tenant.yaml

```yaml
apiVersion: iot.phz/v1
kind: Tenant
metadata:
  name: acme                 # must match the folder name
spec:
  displayName: Acme Labs
  apiKeys:                   # only the SHA-256 of each key is stored
    - name: initial
      sha256: 2c26b46b68ffc68ff99b453c1d30413413422d706483bfa0f98a5e886266e7ae
  allowedProtocols: [modbus, telnet, http]    # optional; empty means all
  # public: true             # serve this tenant without a key
```

To add a key, generate one, hash it and add an entry:

```bash
KEY=$(openssl rand -base64 32); echo "$KEY"; printf %s "$KEY" | sha256sum
```

To revoke a key, remove its entry. Changes to `tenant.yaml` take effect
when the agent restarts.

## What isolation means here

- A key opens only its own tenant. An unknown tenant and a wrong key get
  the same answer, so tenant names cannot be guessed.
- A tenant's manifests see only that tenant's Values, ConfigMaps, Secrets,
  Devices and Simulators.
- In multi-tenant mode manifests cannot read the agent's environment (the
  `env` and `expandenv` template functions are removed), because another
  tenant's settings may live there. Put settings in the tenant's own
  ConfigMaps and Secrets.
- `allowedProtocols` limits which drivers a tenant may use.
- Each tenant can see its own status at `/t/<tenant>/-/status` and switch
  its own simulators; it cannot see other tenants.
- One tenant's broken manifests, failing devices or reload do not affect
  another tenant.

What it does **not** mean - be aware before hosting tenants you do not
trust:

- Manifests are files on the agent's disk. Whoever can write a tenant's
  folder decides which addresses that tenant's Devices connect to, from the
  agent's network position. There is no per-tenant network policy.
- There are no per-tenant rate limits or quotas yet.
- Plugin drivers are shared programs: a tenant's device sessions are
  separate, but they run in the same plugin process as other tenants'.

## Changing a tenant while the agent runs

Edit the tenant's manifests, then ask the agent to read them again:

```bash
curl -X POST -H "Authorization: Bearer $IOT_ADMIN_TOKEN" http://localhost:8790/-/tenants/acme/reload
```

The new manifests are checked first. If they are not valid the reload is
refused with the reason, and the tenant keeps running as it was. Other
tenants are not touched. Requests to the tenant wait for the moment the
switch takes.

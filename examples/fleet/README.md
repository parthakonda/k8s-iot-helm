# Many agents on one page

The edge manager is an app from the store. It asks several agents for
their status and shows what needs attention.

![The edge manager](../../docs/screenshots/edge-manager.png)

## Start two agents

Each in its own terminal. The second one gets another port:

```bash
IOT_ADMIN_TOKEN=demo iot_engine/iot_engine -dir examples/03-jobs
```

```bash
AppPort=8795 IOT_ADMIN_TOKEN=demo iot_engine/iot_engine -tenants examples/04-tenants/tenants
```

## Install and start the edge manager

With a store running ([examples/store](../store/)):

```bash
iot_engine/iot_engine store install edge-manager
```

```
Installed edge-manager 0.1.0 (app) into installed/apps/edge-manager
```

Tell it which agents to watch. `agents.example.json` in this folder lists
the two above, with their admin tokens:

```bash
cp examples/fleet/agents.example.json agents.json
```

```bash
EDGE_MANAGER_TOKEN=fleet-demo installed/apps/edge-manager/edge-manager -agents agents.json
```

Open http://localhost:8792 and enter the token `fleet-demo`.

## What it shows

- One box per agent: reachable or not, and counts of tenants, devices down,
  failing jobs and stopped plugins.
- *Tenants and devices* opens the details: every device with its state,
  every job with its last error.
- *Reload* asks that agent to read that tenant's manifests again.

Stop one of the agents: within a few seconds its box turns to
*unreachable*. In the first agent's own dashboard
(http://localhost:8790/-/ui, token `demo`) stop a simulator: the edge
manager shows a device down.

## Good to know

- `agents.json` holds the agents' admin tokens. Keep it private
  (`chmod 600 agents.json`). The tokens stay inside the manager and are
  never sent to the browser.
- The same is available as JSON, for scripts:

  ```bash
  curl -H 'Authorization: Bearer fleet-demo' http://localhost:8792/api/fleet
  ```

- This is a first version: it watches and reloads. It does not yet push
  manifests or packages to agents.

Reference: [docs/operations.md](../../docs/operations.md#many-agents-the-edge-manager-app).

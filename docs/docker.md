# Running the suite with Docker Compose

`docker-compose.yml` in the repository root runs every part of the suite on
one machine, from one image:

| Service | Address | What it is |
|---|---|---|
| `store` | http://localhost:8791 | the store, with every driver, device package and app this repository offers |
| `agent` | http://localhost:8790 | an agent. When it starts it installs its drivers and device packages from the store, then runs them against their simulators |
| `agent-tenants` | http://localhost:8795 | a second agent with two tenants and API keys ([examples/04-tenants](../examples/04-tenants/)) |
| `edge-manager` | http://localhost:8792 | both agents on one page |
| `prometheus` | http://localhost:9090 | optional: collects the agents' metrics |

![The agent started by docker compose](screenshots/compose-agent.png)

## Start

You need Docker with the Compose plugin (`docker compose version`).

```bash
cp .env.example .env
```

Open `.env` and set the two tokens. `openssl rand -hex 24` makes one.

```bash
docker compose up --build -d
```

The first build compiles the agent, six plugin drivers and the edge
manager, so it takes a few minutes.

```bash
docker compose ps
```

```
SERVICE         STATUS                    PORTS
agent           Up 28 seconds (healthy)   127.0.0.1:8790->8790/tcp
agent-tenants   Up 33 seconds (healthy)   127.0.0.1:8795->8790/tcp
edge-manager    Up 22 seconds (healthy)   127.0.0.1:8792->8792/tcp
store           Up 33 seconds (healthy)   127.0.0.1:8791->8791/tcp
```

Try it:

```bash
curl -s localhost:8790/metone/status
```

```json
{"device":"metone-01","output":{"bufferedRecords":2,"sampling":false,"state":"stop"}}
```

```bash
curl -s -H "Authorization: Bearer acme-demo-key" localhost:8795/t/acme/thermostat/identify
```

```json
{"device":"thermostat-01","output":"ACME-THERMO-1"}
```

In a browser:

- http://localhost:8790/-/ui - the agent's dashboard; sign in with `IOT_ADMIN_TOKEN`.
- http://localhost:8791 - the store.
- http://localhost:8792 - the edge manager; sign in with `EDGE_MANAGER_TOKEN`.

![The edge manager with both agents](screenshots/compose-edge-manager.png)

Stop it, keeping what the agent installed:

```bash
docker compose down
```

Add `-v` to also delete the volumes.

## Metrics

```bash
docker compose --profile metrics up -d
```

Prometheus then scrapes `/-/metrics` of both agents, using the admin token
from `.env`. Open http://localhost:9090 and query `iot_device_up`.

## Settings

All in `.env`:

| Variable | Default | Meaning |
|---|---|---|
| `IOT_ADMIN_TOKEN` | none, required | the agents' admin token: dashboard, status, metrics |
| `EDGE_MANAGER_TOKEN` | none, required | the edge manager's page |
| `IOT_BIND` | `127.0.0.1` | the address the ports are published on |
| `IOT_INSTALL` | three device packages and six drivers | package names the agent installs from the store when it starts. Empty: none |
| `IOT_SITE` | a Docker volume | the agent's manifest folder. `./my-site` runs a folder of yours |

**The ports are published on this machine only.** The device routes of a
single-tenant agent need no API key, so anyone who can reach port 8790 can
operate the devices. Set `IOT_BIND=0.0.0.0` only on a network you trust, or
use tenants, which have API keys.

## Your own manifests

Put your manifests into a folder laid out like the examples (`devices/`,
`workloads/`, `services/`, ...), and point the agent at it in `.env`:

```
IOT_SITE=./my-site
IOT_INSTALL=mqtt-driver
```

```bash
docker compose up -d agent
```

After changing a manifest, check and reload without a restart:

```bash
docker compose exec agent iot_engine validate -dir /site
```

```bash
curl -s -X POST -H "Authorization: Bearer $IOT_ADMIN_TOKEN" localhost:8790/-/tenants/default/reload
```

The agent runs as user 10001 inside the container. It can read any folder
that is readable by everyone. For it to install *device packages* into your
folder, the folder must be writable by that user:

```bash
sudo chown -R 10001 my-site
```

Otherwise the install stops with `permission denied`, and the agent does
not start.

A restart installs only what is missing; what is already installed is left
alone, with any change you made to it. To upgrade one package:

```bash
docker compose exec agent iot_engine store install -into /site -plugins /data/drivers metone-6000
```

```bash
docker compose restart agent
```

### Real devices

A device on the network needs nothing special: give its address in a
values file, as each package's page describes. For a device on a serial
adapter, pass the port into the container; the lines are in
`docker-compose.yml`, commented out, under `agent`.

## A signed store

By default the store in this setup is not signed, and the agent says so in
its log when it installs. To sign it, make a key pair once:

```bash
docker compose run --rm --no-deps -v "$PWD:/work" -w /work --user "$(id -u)" store iot_engine store keygen
```

It writes `store-signing.key` (git ignores `*.key`) and prints the public
key. The store's user must be able to read the key file:

```bash
sudo chown 10001 store-signing.key
```

Then add a `docker-compose.override.yml`:

```yaml
services:
  store:
    command: ["store", "-signing-key", "/run/secrets/store_signing_key"]
    secrets: [store_signing_key]
  agent:
    environment:
      IOT_STORE_KEY: "<the public key>"
secrets:
  store_signing_key:
    file: ./store-signing.key
```

With `IOT_STORE_KEY` set, the agent refuses a store whose index is not
signed by that key.

## Good to know

- **One image, three roles.** `docker/entrypoint.sh` starts `agent`,
  `store` or `edge-manager`. Anything else runs as given, for example
  `docker compose run --rm agent iot_engine validate -dir /site`.
- **The store is part of the image.** Its packages are built for the
  machine type the image is built for. Publishing into it is off; a
  published package would be lost when the container is replaced.
- **Python drivers** do not run in this image: it has no Python.
- **Behind a proxy that re-signs HTTPS**, the build needs the proxy's
  certificate. Pass it as a build secret named `extra_ca`
  (`docker build --secret id=extra_ca,src=proxy-ca.crt .`, or `build.secrets`
  in a Compose override) together with the usual `HTTPS_PROXY` build
  argument.
- The second agent's tenants and their demo API keys come from
  `examples/04-tenants`. They are examples; do not expose that agent.

## How this was checked

Built and started with Docker 29 and Compose 5 on Linux (amd64): all four
services became healthy, the agent installed its nine packages from the
store, and the calls above gave the answers shown. Also run: the metrics
profile (both agents scraped), an own manifest folder, a restart with
everything installed, and a signed store with the right and with a wrong
key. Not checked: other machine types (arm64), Docker Desktop on macOS or
Windows, and a serial device passed into the container.

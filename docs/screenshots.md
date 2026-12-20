# Screenshots

Taken from the running suite with a real browser, using the examples in
this repository. To see the same on your machine, follow
[examples/03-jobs](../examples/03-jobs/), [examples/04-tenants](../examples/04-tenants/),
[examples/store](../examples/store/) and [examples/fleet](../examples/fleet/).

## The agent's dashboard

`http://<agent>:8790/-/ui` - drivers, and for each tenant its devices,
jobs, simulators and the requests it answered. Here running
`examples/03-jobs` with all six plugin drivers installed.

![Dashboard, everything healthy](screenshots/dashboard.png)

### A device goes down

One simulator was switched off with its *Stop* button. Within seconds the
device shows *down* with the reason, and the job that reads it counts its
failures. Pressing *Start* brings it back without restarting anything.

![Dashboard with a device down](screenshots/dashboard-device-down.png)

### Several tenants

`examples/04-tenants`: two tenants, each with its own device and API key.

![Dashboard with two tenants](screenshots/dashboard-tenants.png)

The pages follow the browser's light or dark setting:

![Dashboard in the dark colour scheme](screenshots/dashboard-dark.png)

### Signing in

The dashboard asks for the admin token and keeps it for the browser tab
only.

![Dashboard asking for the admin token](screenshots/dashboard-login.png)

## The store

`http://<store>:8791` - everything a store offers, with search and a filter
by type. Each card shows the command that installs it.

![The store](screenshots/store.png)

Filtered to device packages:

![The store, filtered to device packages](screenshots/store-devices.png)

## The edge manager

`http://<manager>:8792` - several agents on one page. Here two agents are
running and a third cannot be reached.

![The edge manager](screenshots/edge-manager.png)

## A device package at work: the MET ONE 6000 particle counter

The [metone-6000](../catalog/devices/metone-6000/) package, installed from
the store into an empty folder and run against the simulator it brings.
**No real counter was involved**: what these pictures show is the package,
the agent and the simulator working together.

In the store:

![The store, searched for metone](screenshots/metone-store.png)

The agent's dashboard after the calls below: the device, its simulator and
the requests answered.

![Dashboard with the MET ONE counter up](screenshots/metone-dashboard.png)

The simulator was then switched off with its *Stop* button, as if the
counter had lost power. The next request fails with HTTP 502 and the
device shows *down* with the reason.

![Dashboard with the MET ONE counter down](screenshots/metone-dashboard-down.png)

The next three pictures are not browser pages. They are the output of the
commands shown, captured from the running agent and drawn as an image.

Reading the counter:

![Identity, latest sample and channels](screenshots/metone-read.png)

Controlling it: start, settings, an alarm limit, a buffered record with
alarms, a refused request, stop.

![Start, settings, buffered record, stop](screenshots/metone-control.png)

The package's automated tests: over Modbus TCP, with the alternative
settings, and over Modbus RTU on a simulated serial line.

![The package tests passing](screenshots/metone-tests.png)

## The suite under Docker Compose

`docker compose up` as [docker.md](docker.md) describes. The first picture
is the output of the commands shown, drawn as an image; the other two are
browser pages.

![The services running, and three calls](screenshots/compose-running.png)

The agent, with the six plugin drivers and three device packages it
installed from the store when it started:

![The agent's dashboard under Compose](screenshots/compose-agent.png)

The edge manager with both agents:

![The edge manager under Compose](screenshots/compose-edge-manager.png)

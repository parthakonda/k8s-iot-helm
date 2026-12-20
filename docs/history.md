# Project history

This is the development plan the project started with, kept as it was
written. For where things stand now, see [status.md](status.md).

## Development Plan

We're symmetrically trying out both `breadth` and `depth`. So that we can quickly change/update the approach.

### Phase - 1
In this phase we will try with `single protocol` (kind) with `single device` and try to see most of the
actions are accomodated or not. We're trying with Telnet protocol for balance agent.

- [x] Project Setup
- [x] List various required packages
- [x] Reading Yaml
- [x] Dynamic routing with Yaml
- [x] Execute commands dynamically from user
- [x] Integrate Template Engine (for input & output response formatting)

### Phase - 2
In this phase we will try with `single protocol` (kind) with `multiple devices`. The goal of this phase is to validate that the arranged pattern is suitable for other devices of same protocol or not. And try different variations of api.

### Phase - 3
In this phase we'll try to simulate the pattern with `multiple protocols` with `single device` available. And identify common pattern and make the attributes standardise.

### Phase - 4
- [x] Organize code clearly with seperate packages
- [x] Have a `contrib` package which is for open source contribution.
- [x] Change from synchronous execution to channel + async to sync way of executing things
- [x] Add support for configmaps
- [x] Add support for secrets
- [x] Add support for auto-discover kind
- [x] Device resource, label selectors and pluggable drivers
- [x] Schema validation at startup and declared request inputs
- [x] Tests against simulated devices
- [ ] Add support for jobs (These are helpful to get the heartbeat for X seconds)
- [ ] Add support for hooks for extending the core
- [ ] Add code-conduct for repo
- [ ] Add style-guide and linter to the repo.

### Phase - 5
- [x] Cli support
- [x] Abstract all the underlying code

Example:

`iotagent help`
```
list - lists all the available agents
create - creates new agent
remove - removes the agent
install - installs the agent
describe - describe all the details of agent
deploy - deploys the agent
run - runs the agent
```

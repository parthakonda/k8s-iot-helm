# Quick POC on trying configuration based unified device agent

## Goal

The idea is to read the input from configuration (xml/json/yaml) and execute commands and return back the results

#### Yaml Vs xml Vs json

With help of go templates, and reference from k8 yaml way of doing things. We can leverage the concept and implementation of yaml based things.


#### Packages required
We need to work with HTTP and Telnet(TCP Sockets).

- Gin (Community suggested fastest web framework for exposing the API's)
- net (For connecting with TCP Sockets, In Built Package)
- gabs (github.com/Jeffail/gabs v1.4.0) - For working with conversion of dynamic string into JSON and operating on the json.

`TODO`: Yet to fill the other things too.

## Design Goal, Inspiratin and references
There are mainly 3 parts at a high-level
- How we onboard a device
- How we let the dev/user to configure/implement the device
- How the internal queueing, invoking and responding to device commands.

The configuration based thing, we inspired from Kubernetes and Helm.
#### TODO: Yet to document the rest of the phases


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

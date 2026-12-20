# The store

The store is where extensions are shared: drivers, device packages,
simulators and apps. It is a folder of files served over HTTP, so you can
run your own - for a company, a site, or just your laptop.

## Packages

A package is a folder with a `package.yaml`:

```yaml
apiVersion: iot.phz/v1
kind: Package
metadata:
  name: lasair-counter          # lower-case letters, digits, dashes
spec:
  type: device                  # driver, device, simulator or app
  version: 1.0.0
  description: Particle counter over Modbus TCP
  author: Your name
  license: MIT
  protocols: [modbus]           # what it adds (driver) or needs (device)
  requires: [mqtt-driver]       # packages to install first
  command: ["./my-driver"]      # the program, for a driver, simulator program or app
  platform: linux/amd64         # for a compiled program; leave out when it runs anywhere
```

| Type | Contains | Installed into |
|---|---|---|
| `driver` | a program that adds a protocol ([sdk.md](sdk.md)) | `installed/drivers` |
| `device` | manifests for one device model: `devices/`, `workloads/`, `services/`, and usually `simulators/` so that it runs without hardware; also `jobs/`, `configmap/`, `secrets/`, `values/` | a manifest folder (`userspec`, or a tenant's) |
| `simulator` | `simulators/` manifests, or a program that plays a device | the manifest folder, or `installed/drivers` |
| `app` | a program that runs next to agents, such as `edge-manager` | `installed/apps` |

A device package is the answer to "is there a driver for my device?": it
needs no code, only the manifests that describe the device on top of a
protocol driver. Start one with `iot_engine new device <name>`.

Build the archive:

```bash
iot_engine package build my-package        # writes store/packages/<name>-<version>.tar.gz
```

The archive is reproducible: the same content gives the same bytes.

## Using a store

```bash
iot_engine store search              # everything
```

```bash
iot_engine store search -type driver mqtt
```

```bash
iot_engine store install lasair-counter          # newest version
```

```bash
iot_engine store install lasair-counter@1.0.0
```

```bash
iot_engine store list
```

```bash
iot_engine store uninstall lasair-counter
```

| Flag | Default | |
|---|---|---|
| `-store` | `$IOT_STORE`, else `http://localhost:8791` | the store's address |
| `-key` | `$IOT_STORE_KEY` | the store's public key; with it the index must be signed by that key |
| `-into` | `userspec` | manifest folder for device and simulator packages; for a tenant use `-into tenants/acme` |
| `-plugins` | `installed/drivers` | folder for drivers; the agent reads the same folder by default |
| `-apps` | `installed/apps` | folder for apps |

Packages named in `requires` are installed first. After installing, restart
the agent, or reload the tenant for manifest-only packages
([tenants.md](tenants.md)).

A device package's files land under the package's name
(`userspec/workloads/lasair-counter/...`), so they do not mix with your own
and can be removed again.

The store only ever replaces or removes folders that it installed itself.
If a folder with a package's name is already there and did not come from
the store, the install is refused and nothing is touched.

### What is checked on install

- Every archive must match the SHA-256 recorded in the store's index.
- With `-key`, the index itself must carry a valid signature by the
  publisher. Then neither the store's host nor anyone on the network can
  swap a package. **Use a key whenever you install programs** (drivers,
  simulator programs, apps): a driver runs with the agent's rights.
- Archives are unpacked defensively: nothing outside the destination, no
  links or special files, with size limits.

Without `-key` the client trusts whatever the address serves; it says so
when it installs a program.

## Running a store

```bash
scripts/build-store.sh               # fills ./store with everything in this repository
```

```bash
iot_engine store serve -dir store -listen 127.0.0.1:8791
```

The web page at the store's address lists the packages, with search and a
type filter.

A store folder looks like this, and can be hosted by any static web server
instead:

```
store/
  index.json         what the store offers (rebuilt by "store index")
  index.json.sig     signature of index.json, if you sign
  packages/          the archives
```

### Signing

```bash
iot_engine store keygen
```

This writes `store-signing.key` (keep it secret) and prints the public key
to hand to your users. Sign the index whenever it is rebuilt:

```bash
iot_engine store index -dir store -signing-key store-signing.key
```

```bash
iot_engine store serve -dir store -signing-key store-signing.key
```

Users then install with the public key:

```bash
iot_engine store install -key "<public key>" mqtt-driver
```

### Publishing

Either drop archives into `store/packages/` and run `store index`, or let
the server accept uploads:

```bash
IOT_STORE_TOKEN=choose-one iot_engine store serve -dir store -signing-key store-signing.key
```

```bash
IOT_STORE_TOKEN=choose-one iot_engine store publish store/packages/my-package-1.0.0.tar.gz
```

A published version never changes: publishing the same name and version
again is refused. Publish a new version instead.

## What the store does not do yet

- No accounts, reviews or ratings: one publish token per store.
- No automatic updates: `store install` again to move to a newer version.
- Programs are built per platform by the publisher; there is no build
  service.

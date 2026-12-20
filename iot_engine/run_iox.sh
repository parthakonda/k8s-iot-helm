#!/bin/sh
# Device addresses and database settings come from this file as environment
# variables (see .env.example for the names).
. /data/package_config.ini
exec /go/bin/agent \
  -schema="/app/systemspec/schemas" \
  -bindings="/app/systemspec/protocols" \
  -services="/app/userspec/services" \
  -workloads="/app/userspec/workloads" \
  -devices="/app/userspec/devices" \
  -configmaps="/app/userspec/configmap" \
  -secrets="/app/userspec/secrets" \
  -values="/app/userspec/values"

#!/bin/sh
source /data/package_config.ini
/go/bin/agent -services="/app/userspec/services" -workloads="/app/userspec/workloads" -schema="/app/systemspec/schemas" -bindings="/app/systemspec/protocols"


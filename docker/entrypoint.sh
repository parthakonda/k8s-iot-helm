#!/bin/sh
# Starts one part of the suite:
#
#   agent [agent flags...]     the IoT agent (default: -dir /site)
#   store                      the store, serving the packages in the image
#   edge-manager               the edge manager
#
# Anything else is run as it is, for example "iot_engine validate -dir /site".
set -eu

fail() { echo "error: $*" >&2; exit 1; }

case "${1:-agent}" in
agent)
  [ $# -gt 0 ] && shift
  # Packages to fetch from the store before starting, by name: drivers go
  # to /data/drivers, device packages into the manifest folder /site.
  if [ -n "${IOT_INSTALL:-}" ]; then
    : "${IOT_STORE:?IOT_INSTALL needs IOT_STORE, the address of the store}"
    folders="-into /site -plugins /data/drivers -apps /data/apps"
    # Only what is missing: a restart keeps what is installed, and any
    # changes made to it. To upgrade a package, install it by hand:
    #   docker compose exec agent iot_engine store install -into /site -plugins /data/drivers <name>
    installed=$(iot_engine store list $folders | cut -d' ' -f1)
    for package in $IOT_INSTALL; do
      if echo "$installed" | grep -qx "${package%%@*}"; then
        echo "$package is installed"
        continue
      fi
      iot_engine store install $folders "$package" || fail "could not install $package from $IOT_STORE"
    done
  fi
  [ $# -gt 0 ] || set -- -dir /site
  exec iot_engine -plugins /data/drivers "$@"
  ;;

store)
  shift
  exec iot_engine store serve -dir /opt/iot/store -listen 0.0.0.0:8791 "$@"
  ;;

edge-manager)
  shift
  agents=${EDGE_MANAGER_AGENTS_FILE:-}
  if [ -z "$agents" ]; then
    # EDGE_MANAGER_AGENTS: "name=url name=url ...", all with IOT_ADMIN_TOKEN.
    : "${EDGE_MANAGER_AGENTS:?set EDGE_MANAGER_AGENTS (name=url ...) or EDGE_MANAGER_AGENTS_FILE}"
    : "${IOT_ADMIN_TOKEN:?set IOT_ADMIN_TOKEN, the agents' admin token}"
    case "$IOT_ADMIN_TOKEN$EDGE_MANAGER_AGENTS" in
      *[\"\\]*) fail "tokens, names and addresses must not contain quotes or backslashes" ;;
    esac
    agents=/tmp/agents.json
    (umask 077
     separator="["
     for entry in $EDGE_MANAGER_AGENTS; do
       printf '%s\n  {"name": "%s", "url": "%s", "token": "%s"}' "$separator" "${entry%%=*}" "${entry#*=}" "$IOT_ADMIN_TOKEN"
       separator=","
     done > "$agents"
     printf '\n]\n' >> "$agents")
  fi
  exec edge-manager -agents "$agents" -listen 0.0.0.0:8792 "$@"
  ;;

*)
  exec "$@"
  ;;
esac

#!/bin/sh
# Builds everything in this repository that the store can offer, for the
# machine it runs on, and puts it into a store folder:
#
#   scripts/build-store.sh [store-folder]        (default: ./store)
#
# Then:   iot_engine/iot_engine store serve -dir <store-folder>
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
store=${1:-"$root/store"}
case "$store" in /*) ;; *) store="$PWD/$store" ;; esac
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
platform="$(go env GOOS)/$(go env GOARCH)"

echo "Building the agent"
(cd "$root/iot_engine" && go build -o iot_engine .)
agent="$root/iot_engine/iot_engine"
mkdir -p "$store/packages"

# Programs: each folder under plugins/ and apps/ that has a package.yaml.
for source in "$root"/plugins/*/ "$root"/apps/*/; do
  [ -f "$source/package.yaml" ] || continue
  name=$(basename "$source")
  module=$(dirname "$source")
  program=$(sed -n 's/^ *command: *\["\.\/\([^"]*\)".*/\1/p' "$source/package.yaml")
  [ -n "$program" ] || { echo "skipping $name: no ./program in its command"; continue; }
  echo "Building $name"
  mkdir -p "$work/$name"
  (cd "$module" && go build -o "$work/$name/$program" "./$name")
  # Copy everything except the Go sources, and stamp the platform.
  (cd "$source" && find . -type f ! -name '*.go' | while read -r file; do
     mkdir -p "$work/$name/$(dirname "$file")" && cp "$file" "$work/$name/$file"; done)
  printf '  platform: %s\n' "$platform" >> "$work/$name/package.yaml"
  "$agent" package build -o "$store/packages" "$work/$name" >/dev/null
done

# Manifest-only packages run anywhere.
for source in "$root"/catalog/*/*/; do
  [ -f "$source/package.yaml" ] || continue
  echo "Packing $(basename "$source")"
  "$agent" package build -o "$store/packages" "$source" >/dev/null
done

if [ -n "${IOT_STORE_SIGNING_KEY:-}" ]; then
  "$agent" store index -dir "$store" -signing-key "$IOT_STORE_SIGNING_KEY"
else
  "$agent" store index -dir "$store"
fi

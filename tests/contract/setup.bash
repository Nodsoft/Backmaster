#!/usr/bin/env bash
# Shared setup for contract and recovery tests. Every process gets a new root.
set -Eeuo pipefail
ROOT=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
fixtures="$ROOT/protocol/v1/fixtures"
core=${BACKMASTER_BIN:-$ROOT/bin/backmaster}
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
trap 'printf "Failed at %s:%s\n" "${BASH_SOURCE[0]}" "$LINENO" >&2; cat "$tmp/calls" "$tmp/err" >&2 || true' ERR
export PATH="$tmp/bin:$PATH" BACKMASTER_INSTALL_ROOT="$tmp/install" BACKMASTER_CONFIG_ROOT="$tmp/config"
install -Dm755 "$fixtures/driver" "$tmp/install/drivers/fake/driver"
install -Dm755 "$fixtures/exporter" "$tmp/install/exporters/fake/exporter"
install -Dm755 "$fixtures/consul" "$tmp/bin/consul"
mkdir -p "$tmp/config/instances.d"
config="$tmp/config/instances.d/test.env"
cat >"$config" <<EOF
# Pass component paths through with their original quoting semantics.
INSTANCE_NAME=test
NODE_NAME=axon
DRIVER=fake
EXPORTER=fake
STAGING_ROOT=$tmp/staging
DRIVER_CONFIG=$tmp/source
EXPORTER_CONFIG=$tmp/destination
DRIVER_SECRET_FILE='$tmp/driver secrets'
EXPORTER_SECRET_FILE="$tmp/exporter secrets"
EOF
touch "$tmp/calls" "$tmp/err"

expect_status() {
    local want=$1 got=0
    shift
    realpath "$core" >"$tmp/expected-core"
    "$core" "$@" >"$tmp/out" 2>"$tmp/err" || got=$?
    if [[ $want != "$got" ]]; then
        printf '%s: expected %s, got %s\n' "$*" "$want" "$got" >&2
        cat "$tmp/out" "$tmp/err" >&2
        return 1
    fi
}

expect_calls() {
    diff -u <(printf '%s\n' "$@") "$tmp/calls"
    : >"$tmp/calls"
}

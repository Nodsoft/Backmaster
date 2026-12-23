#!/usr/bin/env bash
# The source is read-only. Run from an ephemeral Linux checkout so Windows
# permissions and autocrlf cannot change executable behavior.
set -Eeuo pipefail
mkdir source
cd source
cp -R /src/{go.mod,go.sum,cmd,internal,tests,bin,protocol,drivers,exporters,Makefile} .
find . -type f \( -name '*.bash' -o -name driver -o -name exporter -o -name backmaster \
    -o -path './protocol/v1/fixtures/*' \) -exec sed -i 's/\r$//' {} +
chmod +x bin/backmaster drivers/*/driver exporters/*/exporter
go test ./...
make build
for core in "$PWD/bin/backmaster" "$PWD/dist/backmaster-go"; do
    export BACKMASTER_BIN=$core
    bash tests/contract/run.bash
    bash tests/integration/lock.bash
    for other in "$PWD/bin/backmaster" "$PWD/dist/backmaster-go"; do
        OTHER_BIN=$other bash tests/recovery/run.bash
    done
    if [[ $core == "$PWD/bin/backmaster" ]]; then other="$PWD/dist/backmaster-go"; else other="$PWD/bin/backmaster"; fi
    OTHER_BIN=$other bash tests/e2e/run.bash
done

#!/usr/bin/env bash
# shellcheck source=tests/contract/setup.bash
source "$(dirname "$0")/../contract/setup.bash"
producer=$core
consumer=${OTHER_BIN:-$core}
echo BACKUP_NAME_SUFFIX_MODE=none >>"$config"
parent="$tmp/staging/test"

touch "$tmp/contention"
expect_status 1 run test --force
expect_calls lock
[[ ! -e $parent ]]
touch "$tmp/driver-fail"
rm "$tmp/contention"
expect_status 1 run test --force
expect_calls lock 'driver prepare'
[[ -z $(find "$parent" -name '*.ready') ]]
rm "$tmp/driver-fail"
touch "$tmp/no-space"
expect_status 1 run test --force
expect_calls lock 'driver prepare'
[[ -z $(find "$parent" -mindepth 1 -maxdepth 1 -type d) ]]
rm "$tmp/no-space"

# An interrupted compressor emitted bytes but failed. Nothing can be published.
printf '#!/bin/sh\nprintf partial\nexit 1\n' >"$tmp/bin/gzip"
chmod +x "$tmp/bin/gzip"
echo BACKUP_ARCHIVE_FORMAT=tar.gz >>"$config"
expect_status 1 run test --force
expect_calls lock 'driver prepare'
[[ -z $(find "$parent" -name '*.ready') ]]
rm "$tmp/bin/gzip"
sed -i '/^BACKUP_ARCHIVE_FORMAT=/d' "$config"

for failure in before-upload after-upload after-commit; do
    for format in files tar.zst; do
        sed -i '/^BACKUP_ARCHIVE_FORMAT=/d' "$config"
        echo "BACKUP_ARCHIVE_FORMAT=$format" >>"$config"
        core=$producer
        rm -rf -- "$tmp/remote"
        touch "$tmp/$failure"
        expect_status 1 run test --force
        expect_calls lock 'driver prepare' 'exporter publish'
        ready=("$parent"/*.ready)
        [[ ${#ready[@]} -eq 1 && -s ${ready[0]}/manifest.json ]]
        cp -a "${ready[0]}" "$tmp/sealed"
        case $failure in
            before-upload) [[ ! -e $tmp/remote ]] ;;
            after-upload) [[ -d $tmp/remote && ! -e $tmp/remote/manifest.json ]] ;;
            after-commit) cmp "$tmp/sealed/manifest.json" "$tmp/remote/manifest.json" ;;
        esac
        rm "$tmp/$failure"
        core=$consumer
        if [[ $failure == before-upload ]]; then
            if [[ $format == files ]]; then
                damaged='payload/a space'
            else
                damaged=backup.tar.zst
            fi
            printf 'bad data' >>"${ready[0]}/$damaged"
            expect_status 1 run test --force
            expect_calls lock
            [[ -d ${ready[0]} && ! -e $tmp/remote ]]
            cp "$tmp/sealed/$damaged" "${ready[0]}/$damaged"
            touch "${ready[0]}/untracked"
            expect_status 1 run test --force
            expect_calls lock
            rm "${ready[0]}/untracked"
        fi
        expect_status 0 run test --force
        expect_calls lock 'exporter publish' 'exporter retain'
        [[ ! -e ${ready[0]} ]]
        diff -r "$tmp/sealed" "$tmp/remote"
        rm -rf -- "$tmp/sealed"
        expect_status 0 run test
        expect_calls lock 'exporter latest-epoch'
    done
done

# Terminate only the isolated test process group after payload transfer.
# Retry the exact ready stage in the other implementation.
for signal in TERM KILL; do
    core=$producer
    rm -rf -- "$tmp/remote"
    touch "$tmp/interrupt"
    realpath "$core" >"$tmp/expected-core"
    setsid "$core" run test --force >"$tmp/out" 2>"$tmp/err" &
    pid=$!
    for _ in {1..200}; do
        [[ -e $tmp/publishing ]] && break
        kill -0 "$pid" 2>/dev/null || break
        sleep .05
    done
    [[ -e $tmp/publishing ]]
    kill -s "$signal" -- "-$pid"
    if wait "$pid"; then echo "Unexpected success after $signal" >&2; exit 1; fi
    expect_calls lock 'driver prepare' 'exporter publish'
    ready=("$parent"/*.ready)
    [[ ${#ready[@]} -eq 1 && -s ${ready[0]}/manifest.json ]]
    [[ ! -e $tmp/remote/manifest.json ]]
    cp "${ready[0]}/manifest.json" "$tmp/interrupted"
    rm "$tmp/interrupt" "$tmp/publishing" "$tmp/block"
    core=$consumer
    expect_status 0 run test --force
    expect_calls lock 'exporter publish' 'exporter retain'
    cmp "$tmp/interrupted" "$tmp/remote/manifest.json"
    [[ ! -e ${ready[0]} ]]
done

touch "$tmp/retain-fail"
expect_status 1 run test --force
expect_calls lock 'driver prepare' 'exporter publish' 'exporter retain'
[[ -s $tmp/remote/manifest.json && -z $(find "$parent" -name '*.ready') ]]
rm "$tmp/retain-fail"

# An invalid ready stage must remain available for diagnosis.
mkdir -p "$parent/legacy.ready/payload"
echo malformed >"$parent/legacy.ready/manifest.json"
expect_status 1 run test --force
expect_calls lock
grep -qx malformed "$parent/legacy.ready/manifest.json"
cp "$fixtures/legacy.json" "$parent/legacy.ready/manifest.json"
echo sample >"$parent/legacy.ready/payload/data"
(cd "$parent/legacy.ready" && sha256sum payload/data >checksums.sha256)
jq '.created_epoch="yesterday"' "$fixtures/legacy.json" >"$parent/legacy.ready/manifest.json"
expect_status 1 run test
expect_calls lock
[[ -d $parent/legacy.ready ]]
jq '.schema=2 | del(.created_epoch)' "$fixtures/legacy.json" >"$parent/legacy.ready/manifest.json"
expect_status 1 run test
expect_calls lock
[[ -d $parent/legacy.ready ]]
cp "$fixtures/legacy.json" "$parent/legacy.ready/manifest.json"
expect_status 0 run test
expect_calls lock 'exporter publish' 'exporter retain'
cmp "$fixtures/legacy.json" "$tmp/remote/manifest.json"
[[ ! -e $parent/legacy.ready ]]
echo "Recovery passed for $producer -> $consumer"

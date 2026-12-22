#!/usr/bin/env bash
set -Eeuo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
mkdir -p "$TMP/bin" "$TMP/remote" "$TMP/stage/payload"

cat >"$TMP/config.env" <<'CONFIG'
RCLONE_DESTINATION=remote:bucket
RETENTION_DAYS=1
MINIMUM_REDUNDANCY=2
WAL_RETENTION_DAYS=15
CONFIG
printf 'archive\n' >"$TMP/stage/payload/base.tar.gz"
printf 'sum\n' >"$TMP/stage/checksums.sha256"
cat >"$TMP/stage/manifest.json" <<'JSON'
{"schema":1,"backup_name":"2026-08-02-006-axon","created_epoch":1785683663}
JSON

for entry in '2026-08-02-005-myelin 1785500000' \
    '2026-07-20-004-axon 1784500000'; do
    read -r name epoch <<<"$entry"
    mkdir -p "$TMP/remote/bucket/basebackups/$name"
    printf '{"schema":1,"backup_name":"%s","created_epoch":%s}\n' \
        "$name" "$epoch" \
        >"$TMP/remote/bucket/basebackups/$name/manifest.json"
done

cat >"$TMP/bin/rclone" <<'RCLONE'
#!/usr/bin/env bash
set -Eeuo pipefail
map_path() { printf '%s/%s\n' "$TEST_REMOTE" "${1#remote:}"; }
command="$1"; shift
case "$command" in
    copy)
        source="$1"; destination="$(map_path "$2")"
        mkdir -p "$destination"
        cp -R "$source"/. "$destination"/
        rm -f "$destination/manifest.json"
        printf 'payload\n' >>"$TEST_LOG"
        ;;
    copyto)
        source="$1"; destination="$(map_path "$2")"
        mkdir -p "$(dirname "$destination")"; cp "$source" "$destination"
        printf 'manifest\n' >>"$TEST_LOG"
        ;;
    lsjson)
        root="$(map_path "$1")"
        find "$root/basebackups" -mindepth 2 -maxdepth 2 -type f -name manifest.json -printf 'basebackups/%P\n' | jq -Rn '[inputs | {Path:.}]'
        [[ ! -e $TEST_REMOTE/fail-listing ]] || exit 5
        ;;
    cat) cat "$(map_path "$1")" ;;
    lsd) exit 0 ;;
    purge)
        destination="$(map_path "$1")"
        rm -rf -- "$destination"
        printf 'purge %s\n' "$1" >>"$TEST_LOG"
        ;;
    delete)
        printf 'delete %s %s\n' "$1" "$*" >>"$TEST_LOG"
        ;;
    *) exit 64 ;;
esac
RCLONE
chmod +x "$TMP/bin/rclone"

run_exporter() {
    PATH="$TMP/bin:$PATH" TEST_REMOTE="$TMP/remote" TEST_LOG="$TMP/log" \
        EXPORTER_CONFIG="$TMP/config.env" "$ROOT/exporters/rclone/exporter" "$@"
}

run_exporter publish "$TMP/stage"
[[ "$(paste -sd, "$TMP/log")" == payload,manifest ]] || { echo "manifest was not uploaded last" >&2; exit 1; }
[[ "$(run_exporter latest-epoch)" == 1785683663 ]] || { echo "latest epoch mismatch" >&2; exit 1; }
[[ "$(run_exporter next-serial 2026-08-02)" == 7 ]] || { echo "serial mismatch" >&2; exit 1; }

# A missing acknowledgement can be retried without rewriting committed objects.
backup="$TMP/remote/bucket/basebackups/2026-08-02-006-axon"
: >"$TMP/log"
run_exporter publish "$TMP/stage"
cp -r "$TMP/stage" "$TMP/replacement"
echo replacement >"$TMP/replacement/payload/base.tar.gz"
echo different >"$TMP/replacement/checksums.sha256"
if run_exporter publish "$TMP/replacement" 2>"$TMP/err"; then exit 1; fi
grep -q 'committed payload differs' "$TMP/err"
echo '{"backup_name":"2026-08-02-006-axon","created_epoch":2}' >"$TMP/replacement/manifest.json"
if run_exporter publish "$TMP/replacement" 2>"$TMP/err"; then exit 1; fi
grep -q 'already committed' "$TMP/err"
diff -r "$TMP/stage" "$backup"
[[ ! -s "$TMP/log" ]]

for epoch in null '"100"' -1 1.5 1000000000000000; do
    jq --argjson epoch "$epoch" '.backup_name="invalid-time" | .created_epoch=$epoch' \
        "$TMP/stage/manifest.json" >"$TMP/replacement/manifest.json"
    if run_exporter publish "$TMP/replacement" 2>"$TMP/err"; then exit 1; fi
    [[ ! -s $TMP/log && ! -e $TMP/remote/bucket/basebackups/invalid-time ]]
done

for serial in 008 009 010; do
    name="2026-09-10-$serial-axon"
    mkdir "$TMP/remote/bucket/basebackups/$name"
    printf '{"backup_name":"%s","created_epoch":1}\n' "$name" >"$TMP/remote/bucket/basebackups/$name/manifest.json"
    [[ "$(run_exporter next-serial 2026-09-10)" == "$((10#$serial + 1))" ]]
done

touch "$TMP/remote/fail-listing"
for verb in latest-epoch next-serial retain publish; do
    arg=2026-09-10
    if [[ $verb == publish ]]; then arg="$TMP/stage"; fi
    status=0
    run_exporter "$verb" "$arg" >"$TMP/out" 2>"$TMP/err" || status=$?
    [[ $status == 1 && ! -s $TMP/log && ! -s $TMP/out ]]
done
rm "$TMP/remote/fail-listing"
# A manifest must never direct retention to another backup's directory.
echo '{"backup_name":"2026-08-02-006-axon","created_epoch":1}' >"$TMP/remote/bucket/basebackups/$name/manifest.json"
if run_exporter retain 2>"$TMP/err"; then exit 1; fi
[[ ! -s $TMP/log ]]
printf '{"backup_name":"%s","created_epoch":1}\n' "$name" >"$TMP/remote/bucket/basebackups/$name/manifest.json"

mkdir -p "$TMP/archive-stage"
printf 'bundled backup\n' >"$TMP/archive-stage/backup.zip"
archive_sha="$(sha256sum "$TMP/archive-stage/backup.zip")"
jq -n --arg sha "${archive_sha%% *}" \
    '{schema:2,backup_name:"2026-08-03-001-axon",created_epoch:1784000000,
      artifact:{layout:"archive",format:"zip",file:"backup.zip",compression_level:6,sha256:$sha}}' \
    >"$TMP/archive-stage/manifest.json"
run_exporter publish "$TMP/archive-stage"
[[ -f "$TMP/remote/bucket/basebackups/2026-08-03-001-axon/backup.zip" ]]
printf 'corrupt\n' >>"$TMP/archive-stage/backup.zip"
if run_exporter publish "$TMP/archive-stage" >/dev/null 2>&1; then
    echo "rclone accepted an archive checksum mismatch" >&2
    exit 1
fi

run_exporter retain
[[ -d "$TMP/remote/bucket/basebackups/2026-08-02-005-myelin" ]]
[[ ! -e "$TMP/remote/bucket/basebackups/2026-07-20-004-axon" ]]
grep 'delete .*objects/wal.*--min-age 15d' "$TMP/log" >/dev/null || {
    echo "WAL retention was not applied" >&2
    exit 1
}

sed -i 's/^RETENTION_DAYS=1$/RETENTION_DAYS=unlimited/' "$TMP/config.env"
sed -i 's/^WAL_RETENTION_DAYS=15$/WAL_RETENTION_DAYS=none/' "$TMP/config.env"
: >"$TMP/log"
run_exporter retain
[[ ! -s "$TMP/log" ]] || {
    echo "unlimited retention still removed remote data" >&2
    exit 1
}

sed -i 's/^RETENTION_DAYS=unlimited$/RETENTION_DAYS=invalid/' "$TMP/config.env"
if run_exporter retain >/dev/null 2>&1; then
    echo "invalid retention was accepted" >&2
    exit 1
fi

echo "rclone exporter tests passed"

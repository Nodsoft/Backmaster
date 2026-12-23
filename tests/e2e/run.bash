#!/usr/bin/env bash
# Real PostgreSQL, Consul and selected exporter. No production config is read.
set -Eeuo pipefail
umask 077
ROOT=$(cd -- "$(dirname -- "$0")/../.." && pwd)
core=$(realpath "${BACKMASTER_BIN:-$ROOT/bin/backmaster}")
# shellcheck source=tests/infrastructure/consul.bash
source "$ROOT/tests/infrastructure/consul.bash"
((EUID != 0)) || { echo 'Run the PostgreSQL drill as an unprivileged user.' >&2; exit 1; }
if ! command -v pg_ctl >/dev/null; then
    pgbin=$(pg_config --bindir)
    export PATH="$pgbin:$PATH"
fi
exporter=${E2E_EXPORTER:-rclone}
case $exporter in
    rclone) command -v rclone >/dev/null ;;
    azcopy)
        command -v azcopy >/dev/null
        [[ ${E2E_AZURE_CONTAINER:?} =~ ^https://[a-z0-9]+\.blob\.core\.windows\.net/[a-z0-9-]+$ ]]
        : "${E2E_AZURE_SAS:?A short-lived test container SAS is required}"
        ;;
    *) echo 'E2E_EXPORTER must be rclone or azcopy' >&2; exit 64 ;;
esac
tmp=$(mktemp -d /tmp/backmaster-e2e.XXXXXXXX)
cleanup() {
    local status=$? dir
    trap - EXIT
    for dir in "$tmp"/source "$tmp"/target-*; do
        if [[ -s $dir/postmaster.pid ]]; then
            pg_ctl -D "$dir" -m immediate -w stop >/dev/null || status=1
        fi
    done
    if [[ -n ${consul_pid:-} ]]; then
        kill "$consul_pid" 2>/dev/null || :
        wait "$consul_pid" || :
    fi
    if [[ -n ${azure_prefix:-} && -f $tmp/published ]]; then
        azcopy remove "$azure_prefix?${sas}" --recursive=true --output-level=quiet \
            >"$tmp/cleanup.log" 2>&1 || { echo "Clean up test prefix $azure_prefix" >&2; status=1; }
    fi
    rm -rf -- "$tmp"
    exit "$status"
}
trap cleanup EXIT
trap 'echo "E2E failed at $LINENO" >&2' ERR
export HOME="$tmp" PGHOST="$tmp" PGPORT=5433 PGUSER=source_admin PGDATABASE=postgres
unset PGSERVICE PGSERVICEFILE PGHOSTADDR PGOPTIONS
export BACKMASTER_CONFIG_ROOT="$tmp/config" BACKMASTER_INSTALL_ROOT="${E2E_INSTALL_ROOT:-$ROOT}"
mkdir -p "$tmp/config/instances.d" "$tmp/remote/basebackups" "$tmp/.config/rclone"
touch "$tmp/.config/rclone/rclone.conf"
if [[ $exporter == azcopy ]]; then
    azure_prefix="$E2E_AZURE_CONTAINER/backmaster-e2e-$(cat /proc/sys/kernel/random/uuid)"
    sas=${E2E_AZURE_SAS#\?}
    unset E2E_AZURE_SAS
    export AZCOPY_LOG_LOCATION="$tmp" AZCOPY_JOB_PLAN_LOCATION="$tmp"
fi
start_consul "$tmp"

start_pg() {
    local data=$1 port=$2
    # No TCP and only a private Unix socket, including during physical recovery.
    # Keep shared-memory files inside this disposable cluster (also works
    # when the test user's POSIX IPC objects are reaped between sessions).
    pg_ctl -w -t 45 -D "$data" -l "$data.log" -o "-h '' -k $tmp -p $port -F -c dynamic_shared_memory_type=mmap" start \
        >/dev/null || { tail -50 "$data.log" >&2; return 1; }
}
sql() { psql -X -v ON_ERROR_STOP=1 -Atq "$@"; }
initdb -D "$tmp/source" -U "$PGUSER" -A trust --no-sync >/dev/null
start_pg "$tmp/source" "$PGPORT"
sql <<'SQL'
CREATE ROLE owner_test;
CREATE DATABASE application TEMPLATE template0 OWNER owner_test LC_COLLATE 'C' LC_CTYPE 'C';
REVOKE ALL ON DATABASE application FROM PUBLIC, owner_test;
ALTER DATABASE application SET work_mem TO '12MB';
ALTER DATABASE application CONNECTION LIMIT 5;
ALTER ROLE source_admin IN DATABASE application SET search_path TO public, pg_catalog;
CREATE DATABASE excluded;
\connect application
CREATE TABLE widgets(id integer PRIMARY KEY, label text);
ALTER TABLE widgets OWNER TO owner_test;
INSERT INTO widgets VALUES(1,'original');
SQL

write_config() {
    local mode=$1 dump=$2 layout=$3 prefix=${4:-}
    if [[ $mode == physical ]]; then dump=custom; fi
    cat >"$tmp/config/instances.d/test.env" <<EOF
INSTANCE_NAME=test
NODE_NAME=preferred
DRIVER=postgres
EXPORTER=$exporter
DRIVER_CONFIG=$tmp/source.env
EXPORTER_CONFIG=$tmp/destination.env
STAGING_ROOT=$tmp/state
BACKUP_NAME_MODE=daily-serial
BACKUP_NAME_SUFFIX_MODE=none
BACKUP_ARCHIVE_FORMAT=$layout
EOF
    cat >"$tmp/source.env" <<EOF
PGHOST=$PGHOST
PGPORT=$PGPORT
PGUSER=$PGUSER
PG_BACKUP_MODE=$mode
PG_LOGICAL_FORMAT=$dump
PG_CHECKPOINT=fast
PG_DATABASE_INCLUDE=application
PG_DATABASE_EXCLUDE=excluded
EOF
    cat >"$tmp/destination.env" <<EOF
RETENTION_DAYS=unlimited
WAL_RETENTION_DAYS=unlimited
EOF
    if [[ $exporter == rclone ]]; then
        mkdir -p "$tmp/remote$prefix/basebackups"
        printf 'RCLONE_DESTINATION=%s/remote%s\n' "$tmp" "$prefix" >>"$tmp/destination.env"
    else
        printf 'AZCOPY_DESTINATION=%s%s\n' "$azure_prefix" "$prefix" >>"$tmp/destination.env"
        printf 'AZCOPY_SAS_TOKEN=%q\n' "$sas" >"$tmp/secret"
        printf 'EXPORTER_SECRET_FILE=%s/secret\n' "$tmp" >>"$tmp/config/instances.d/test.env"
    fi
}

fetch_backup() {
    local name=$1 dest=$2 layout=$3 driver=${4:-postgres} prefix=${5:-}
    mkdir "$dest"
    if [[ $exporter == rclone ]]; then
        rclone copy "$tmp/remote$prefix/basebackups/$name" "$dest"
    else
        azcopy copy "$azure_prefix$prefix/basebackups/$name/*?$sas" "$dest/" \
            --recursive=true --output-level=quiet >"$tmp/download.log" 2>&1
    fi
    (
        cd "$dest"
        jq -e --arg name "$name" --arg driver "$driver" '.backup_name == $name and .schema == 2 and
            .instance == "test" and .driver == $driver and .node == "preferred"' manifest.json >/dev/null
        if [[ $layout != files ]]; then
            jq -e --arg f "$layout" '.artifact.layout == "archive" and .artifact.format == $f
                and .artifact.file == ("backup." + $f)' manifest.json >/dev/null
            printf '%s  backup.%s\n' "$(jq -er .artifact.sha256 manifest.json)" "$layout" | sha256sum -c -
            case $layout in
                zip) unzip -q backup.zip ;;
                tar.gz|tar.xz|tar.zst) tar -xf "backup.$layout" ;;
            esac
        else
            jq -e '.artifact.layout == "files"' manifest.json >/dev/null
        fi
        sha256sum -c checksums.sha256
    )
}

restore_logical() {
    local target=$1 name=$2 old
    initdb -D "$target" -U target_admin -A trust --no-sync >/dev/null
    start_pg "$target" 5434
    printf 'PGHOST=%s\nPGPORT=5434\nPGUSER=target_admin\n' "$tmp" >"$tmp/target.env"
    if [[ $target == *custom-files ]]; then
        mkdir "$tmp/old-ts" "$tmp/new-ts"
        printf "PG_RESTORE_TABLESPACE_MAP='{\"%s/source-ts\":\"%s/old-ts\"}'\n" "$tmp" "$tmp" >>"$tmp/target.env"
    fi
    "$restore" restore test "$name" --target-config "$tmp/target.env"
    [[ $(sql -p 5434 -c "SELECT count(*) FROM pg_database WHERE datname='excluded'") == 0 ]]
    if [[ $target == *custom-files ]]; then
        sql -p 5434 -d application <<'SQL'
UPDATE widgets SET label='changed';
CREATE ROLE unrelated;
GRANT unrelated TO owner_test;
ALTER ROLE owner_test SET work_mem = '8MB';
SQL
        sql -p 5434 -c 'CREATE DATABASE unrelated'
        sql -p 5434 -d unrelated -c 'CREATE TABLE untouched TABLESPACE app_ts AS SELECT 42 AS n'
        sed -i 's|/old-ts|/new-ts|' "$tmp/target.env"
        if "$restore" restore test --offline --local "$dest" --target-config "$tmp/target.env"; then
            echo 'overwrote a database without permission' >&2
            return 1
        fi
        "$restore" restore test --latest --target-config "$tmp/target.env" --overwrite --dry-run
        [[ $(sql -p 5434 -d application -c 'SELECT label FROM widgets') == changed ]]
        "$restore" restore test --latest --target-config "$tmp/target.env" --overwrite
        [[ $(sql -p 5434 -c "SELECT count(*) FROM pg_database WHERE datname LIKE 'bm_old_%'") == 1 ]]
        [[ $(sql -p 5434 -c "SELECT pg_has_role('owner_test','unrelated','MEMBER')") == f ]]
        [[ $(sql -p 5434 -c "SELECT rolconfig IS NULL FROM pg_roles WHERE rolname='owner_test'") == t ]]
        old=$(sql -p 5434 -c "SELECT datname FROM pg_database WHERE datname LIKE 'bm_old_%'")
        [[ $(sql -p 5434 -d "$old" -c 'SELECT label FROM widgets') == changed ]]
        [[ $(sql -p 5434 -d unrelated -c 'SELECT n FROM untouched') == 42 ]]
        [[ $(sql -p 5434 -d application -c "SELECT pg_tablespace_location(reltablespace) FROM pg_class WHERE relname='widgets'") == "$tmp/new-ts" ]]
        "$restore" restore test --offline --local "$dest" --target-config "$tmp/target.env" --overwrite -- --globals=skip
        sql -d application -c 'ALTER TABLE widgets SET TABLESPACE pg_default'
        sql -c 'DROP TABLESPACE app_ts'
    fi
}

restore_physical() {
    local target=$1 name=$2 wal
    "$restore" restore test "$name" -- --pgdata="$target"
    # Archive a segment with transactions on both sides of the named target.
    sql -d application -c "INSERT INTO widgets VALUES (2,'before')"
    sql -c "SELECT pg_create_restore_point('backmaster_verified')"
    sql -d application -c "INSERT INTO widgets VALUES (3,'after')"
    wal=$(sql -c 'SELECT pg_walfile_name(pg_switch_wal())')
    "$core" driver test wal-archive "$tmp/source/pg_wal/$wal"
    "$core" driver test wal-restore "$wal" "$tmp/retrieved"
    cmp "$tmp/source/pg_wal/$wal" "$tmp/retrieved"
    ln -s "$core" "$tmp/backmaster"
    cat >>"$target/postgresql.conf" <<EOF
restore_command = '$tmp/backmaster driver test wal-restore %f %p'
recovery_target_name = 'backmaster_verified'
recovery_target_action = 'promote'
EOF
    touch "$target/recovery.signal"
    start_pg "$target" 5434
    for _ in {1..120}; do
        [[ $(sql -p 5434 -c 'SELECT pg_is_in_recovery()') == f ]] && break
        sleep .25
    done
    [[ $(sql -p 5434 -c 'SELECT pg_is_in_recovery()') == f ]]
}

interrupt_and_resume() {
    # Keep the real driver and transport. Fail only the final copy of the marker.
    mkdir "$tmp/fault"
    cat >"$tmp/fault/rclone" <<'EOF'
#!/usr/bin/env bash
if [[ $1 == copyto && $2 == */manifest.json ]]; then
    echo "injected manifest upload failure" >&2
    exit 1
fi
export PATH=${PATH#*:}
exec rclone "$@"
EOF
    chmod +x "$tmp/fault/rclone"
    if PATH="$tmp/fault:$PATH" "$core" run test --force >"$tmp/interrupted.log" 2>&1; then
        echo 'Injected publish failure did not interrupt the backup' >&2
        return 1
    fi
    grep -q 'injected manifest upload failure' "$tmp/interrupted.log"
    local ready=("$tmp/state/test/"*.ready)
    [[ ${#ready[@]} -eq 1 ]]
    cp "${ready[0]}/manifest.json" "$tmp/sealed.json"
    local pending
    pending=$(jq -er .backup_name "$tmp/sealed.json")
    [[ -s $tmp/remote/basebackups/$pending/checksums.sha256 ]]
    [[ ! -e $tmp/remote/basebackups/$pending/manifest.json ]]
    # Any second preparation would capture the extra record.
    sql -d application -c "INSERT INTO widgets VALUES(99,'post-seal')"
    # A damaged stage must survive a rollback without a remote commit.
    local file
    file=$(find "${ready[0]}/payload" -type f -print -quit)
    mv "$file" "$tmp/held-back"
    if "$OTHER_BIN" run test --force >"$tmp/corrupt.log" 2>&1; then
        echo 'A damaged stage was committed' >&2
        return 1
    fi
    grep -q 'stage_integrity_failed' "$tmp/corrupt.log"
    [[ ! -e $tmp/remote/basebackups/$pending/manifest.json ]]
    cmp "$tmp/sealed.json" "${ready[0]}/manifest.json"
    mv "$tmp/held-back" "$file"
    "$OTHER_BIN" run test --force >"$tmp/run.log"
    grep -q 'action=export_resume' "$tmp/run.log"
    if grep -q 'action=prepare_start' "$tmp/run.log"; then return 1; fi
    [[ ! -e ${ready[0]} ]]
    cmp "$tmp/sealed.json" "$tmp/remote/basebackups/$pending/manifest.json"
    sql -d application -c 'DELETE FROM widgets WHERE id=99'
}

drill() {
    local mode=$1 dump=$2 layout=$3 name target dest expected=original
    target="$tmp/target-$dump-$layout"
    dest="$tmp/download-$dump-$layout"
    write_config "$mode" "$dump" "$layout"
    if [[ $target == *custom-files ]]; then
        mkdir "$tmp/source-ts"
        sql -c "CREATE TABLESPACE app_ts OWNER owner_test LOCATION '$tmp/source-ts'"
        sql -d application -c 'ALTER TABLE widgets SET TABLESPACE app_ts'
    fi
    "$core" connectivity test
    touch "$tmp/published"
    if [[ $exporter == rclone && -n ${OTHER_BIN:-} && $dump == custom && $layout == files ]]; then
        interrupt_and_resume
    else
        "$core" run test --force >"$tmp/run.log"
    fi
    name=$(sed -nE 's/.*action=export_complete .*backup_name=([^ ]+).*/\1/p' "$tmp/run.log")
    [[ $name =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}-[0-9]{3,}$ ]]
    "$core" health test
    sed -i 's/NODE_NAME=preferred/NODE_NAME=fallback/' "$tmp/config/instances.d/test.env"
    "$core" run test >"$tmp/fallback.log"
    grep -q 'result=skipped reason=fresh_backup_exists' "$tmp/fallback.log"
    local restore=${RESTORE_BIN:-$ROOT/dist/backmaster-go}
    if [[ $mode == logical && $dump == custom && $layout == files ]]; then
        fetch_backup "$name" "$dest" "$layout"
    fi
    if [[ $mode == logical ]]; then
        restore_logical "$target" "$name"
    else
        restore_physical "$target" "$name"
        expected=original,before
    fi
    [[ $(sql -p 5434 -d application -c "SELECT string_agg(label, ',' ORDER BY id) FROM widgets") == "$expected" ]]
    [[ $(sql -p 5434 -d application -c "SELECT tableowner FROM pg_tables WHERE tablename='widgets'") == owner_test ]]
    [[ $(sql -p 5434 -d application -c 'SHOW work_mem') == 12MB ]]
    [[ $(sql -p 5434 -d application -c 'SHOW search_path') == 'public, pg_catalog' ]]
    [[ $(sql -p 5434 -c "SELECT datcollate FROM pg_database WHERE datname='application'") == C ]]
    [[ $(sql -p 5434 -c "SELECT datconnlimit FROM pg_database WHERE datname='application'") == 5 ]]
    local acl expected_acl
    expected_acl=$(sql -c "SELECT coalesce(datacl::text, 'DEFAULT') FROM pg_database WHERE datname='application'")
    acl=$(sql -p 5434 -c "SELECT coalesce(datacl::text, 'DEFAULT') FROM pg_database WHERE datname='application'")
    [[ $expected_acl == '{}' && $acl == "$expected_acl" ]] || {
        echo "Unexpected application ACL on source ($expected_acl) or destination ($acl)" >&2
        return 1
    }
    pg_ctl -w -D "$target" -m fast stop >/dev/null
    echo "Restored $name ($exporter $mode $dump $layout)"
}

drill logical custom files
if [[ ${E2E_FULL:-0} == 1 ]]; then
    for format in zip tar.gz tar.xz tar.zst; do drill logical custom "$format"; done
    drill logical plain files
    drill physical physical files
    if [[ -x $BACKMASTER_INSTALL_ROOT/drivers/mongodb/driver ]]; then
        # shellcheck source=tests/e2e/mongodb.bash
        source "$ROOT/tests/e2e/mongodb.bash"
        mongo_drills
    fi
fi

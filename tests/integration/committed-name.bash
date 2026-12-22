#!/usr/bin/env bash
# shellcheck source=tests/contract/setup.bash
source "$(dirname "$0")/../contract/setup.bash"

# Exercise the deployed v1 exporter against rclone's real local backend.
export HOME="$tmp"
mkdir -p "$HOME/.config/rclone" "$tmp/remote"
touch "$HOME/.config/rclone/rclone.conf"
install -Dm755 "$ROOT/exporters/rclone/exporter" "$tmp/install/exporters/rclone/exporter"
cat >>"$config" <<EOF
EXPORTER=rclone
EXPORTER_SECRET_FILE=
BACKUP_NAME_MODE=daily
BACKUP_NAME_SUFFIX_MODE=none
EOF
cat >"$tmp/destination" <<EOF
RCLONE_DESTINATION=$tmp/remote
RETENTION_DAYS=unlimited
WAL_RETENTION_DAYS=unlimited
EOF
cat >"$tmp/install/drivers/fake/driver" <<'DRIVER'
#!/usr/bin/env bash
set -euo pipefail
cp "$DRIVER_CONFIG" "$2/data"
DRIVER
echo first >"$tmp/source"
expect_status 0 exporter test connectivitycheck
expect_status 3 exporter test latest-epoch
expect_status 0 run test --force
committed=("$tmp/remote/basebackups/"*)
[[ ${#committed[@]} == 1 ]]
cp -a "${committed[0]}" "$tmp/original"

# Simulate lost acknowledgement. Even a backend refusing writes must
# permit cleanup of a byte-identical stage.
cp -a "$tmp/original" "$tmp/staging/test/${committed[0]##*/}.ready"
cat >"$tmp/bin/rclone" <<'RCLONE'
#!/usr/bin/env bash
set -euo pipefail
case "$1" in
    copy|copyto|purge|delete) touch "$HOME/write-attempt"; exit 1 ;;
esac
export PATH=${PATH#*:}
exec rclone "$@"
RCLONE
chmod +x "$tmp/bin/rclone"
expect_status 0 run test --force
grep -q 'action=export_resume' "$tmp/out"
echo replacement >"$tmp/source"
expect_status 1 run test --force
grep -Eq 'already committed|committed payload differs' "$tmp/err"
[[ ! -e $tmp/write-attempt ]]
diff -r "$tmp/original" "${committed[0]}"
cmp "$tmp/source" "$tmp/staging/test/${committed[0]##*/}.ready/payload/data"
echo "Committed backup collision and retry passed for $core"

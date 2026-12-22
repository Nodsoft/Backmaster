#!/usr/bin/env bash
# shellcheck source=tests/contract/setup.bash
source "$(dirname "$0")/setup.bash"

expect_status 0 --version
grep -Eq '^backmaster .+$' "$tmp/out"
expect_status 64 driver test
expect_status 64 run
expect_status 64 run test --force --dry-run
expect_status 64 run test --locked --force
expect_status 64 run test ''
expect_status 64 run missing --force --dry-run
expect_status 64 health test another
expect_status 64 health
expect_status 64 connectivity test another
expect_status 64 --version extra
expect_status 64 --help extra
[[ ! -s $tmp/calls && ! -e $tmp/staging && ! -e $tmp/remote ]]
expect_status 64 unknown
expect_status 1 connectivity ../test
expect_status 0 driver test defaults
diff -u "$fixtures/defaults.txt" "$tmp/out"

args=('with spaces' '' '--force' 'a*b' '雪' $'line\nbreak')
expect_status 17 driver test extension "${args[@]}"
cmp <(printf '%s\0' "$PWD" "${args[@]}") "$tmp/out"
grep -Fxq diagnostics "$tmp/err"
expect_status 3 exporter test latest-epoch
[[ ! -s $tmp/out ]]
expect_status 0 exporter test next-serial 2026-01-08
cmp <(printf '7\n') "$tmp/out"
expect_calls 'driver defaults' 'driver extension' 'exporter latest-epoch' 'exporter next-serial'

expect_status 0 connectivity test
expect_status 0 health test
touch "$tmp/unhealthy"
expect_status 2 health test
expect_calls 'driver connectivitycheck' 'exporter connectivitycheck' 'driver healthcheck' \
    'exporter healthcheck' 'driver healthcheck'

echo BACKUP_NAME_SUFFIX_MODE=none >>"$config"
expect_status 1 run test --locked
[[ ! -s $tmp/calls ]]
touch "$tmp/change-lock"
expect_status 1 run test --force
expect_calls lock
rm "$tmp/change-lock"
sed -i '/^CONSUL_LOCK_KEY=/d' "$config"
echo CONSUL_LOCK_KEY=-bad >>"$config"
expect_status 1 run test --force
[[ ! -s $tmp/calls ]]
sed -i '/^CONSUL_LOCK_KEY=/d' "$config"
expect_status 0 run test
expect_calls lock 'exporter latest-epoch' 'driver prepare' 'exporter publish' 'exporter retain'
grep -q 'source diagnostics' "$tmp/err"
grep -q 'action=prepare_complete' "$tmp/out"
grep -q 'action=export_complete' "$tmp/out"
grep -q 'action=retention_complete' "$tmp/out"
manifest="$tmp/remote/manifest.json"
jq -e '(.created_epoch > 0) and (.backup_name | test("^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{6}Z$"))' "$manifest" >/dev/null
diff -u <(jq -S . "$fixtures/schema2.json") <(jq -S 'del(.created_epoch,.backup_name)' "$manifest")
(cd "$tmp/remote" && sha256sum --check checksums.sha256)
expect_status 0 run test
expect_calls lock 'exporter latest-epoch'
grep -q 'result=skipped reason=fresh_backup_exists' "$tmp/out"

printf 'invalid\n' >"$tmp/epoch"
expect_status 1 run test
touch "$tmp/lookup-fail"
expect_status 1 run test
expect_calls lock 'exporter latest-epoch' lock 'exporter latest-epoch'
expect_status 0 run test --force
expect_calls lock 'driver prepare' 'exporter publish' 'exporter retain'

# A native executable obeys the same argument contract without a shebang.
install -Dm755 /usr/bin/printf "$tmp/install/drivers/native/driver"
sed -i 's/^DRIVER=fake$/DRIVER=native/' "$config"
expect_status 0 driver test '%s\0' "${args[@]}"
cmp <(printf '%s\0' "${args[@]}") "$tmp/out"

# Only the migration checker understands this command. Never source the
# incompatible fixture through Bash.
expect_status 0 --help
if grep -q 'check-config' "$tmp/out"; then
    # Both executables must be accessible before even a direct command runs.
    if ((EUID != 0)); then
        chmod 641 "$tmp/install/exporters/fake/exporter"
        expect_status 1 check-config test
        expect_status 1 driver test '%s' should-not-run
        [[ ! -s $tmp/out ]]
        chmod 755 "$tmp/install/exporters/fake/exporter"
    fi
    expect_status 0 check-config test
    expect_status 0 check-config --all
    printf '%s\n' "TOKEN=\$(touch \"$tmp/sentinel\") # VALUE_MUST_NOT_LEAK" >>"$config"
    expect_status 1 check-config --all
    grep -Eq 'test.env.*line [0-9]+' "$tmp/err"
    [[ ! -e $tmp/sentinel ]]
    if grep -Fq 'VALUE_MUST_NOT_LEAK' "$tmp/err" "$tmp/out"; then exit 1; fi
fi
echo "Protocol v1 passed for $core"

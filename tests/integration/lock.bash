#!/usr/bin/env bash
# shellcheck source=tests/contract/setup.bash
source "$(dirname "$0")/../contract/setup.bash"
# shellcheck source=tests/infrastructure/consul.bash
source "$ROOT/tests/infrastructure/consul.bash"

cleanup() {
    rm -f "$tmp/hold-driver"
    if [[ -n ${first:-} ]]; then wait "$first" || :; fi
    if [[ -n ${consul_pid:-} ]]; then
        kill "$consul_pid" 2>/dev/null || :
        wait "$consul_pid" || :
    fi
    rm -rf -- "$tmp"
}
trap cleanup EXIT
# Reuse the fixtures with a real, private Consul agent and lock process.
rm "$tmp/bin/consul"
start_consul "$tmp"
echo BACKUP_NAME_SUFFIX_MODE=none >>"$config"
echo CONSUL_LOCK_TIMEOUT=1s >>"$config"

touch "$tmp/hold-driver"
timeout 45 "$core" run test --force >"$tmp/first.log" 2>&1 &
first=$!
for _ in {1..200}; do
    [[ -e $tmp/preparing ]] && break
    kill -0 "$first" 2>/dev/null || break
    sleep 0.1
done
[[ -e $tmp/preparing ]] || { cat "$tmp/first.log" >&2; exit 1; }
consul kv get -recurse service/backmaster/test | grep -q '^service/backmaster/test'

# The force flag must not bypass contention. Exit 124 (test timeout)
# and 2 (child failure) are both incorrect for a failed acquisition.
status=0
timeout 15 "$core" run test --force >"$tmp/out" 2>"$tmp/err" || status=$?
[[ $status == 1 ]]
[[ $(cat "$tmp/calls") == 'driver prepare' ]]
rm "$tmp/hold-driver"
wait "$first"
first=
expect_calls 'driver prepare' 'exporter publish' 'exporter retain'

# Allow for the agent's lock delay after session teardown.
sed -i 's/^CONSUL_LOCK_TIMEOUT=.*/CONSUL_LOCK_TIMEOUT=30s/' "$config"
expect_status 0 run test
expect_calls 'exporter latest-epoch'
grep -q 'result=skipped reason=fresh_backup_exists' "$tmp/out"

# The failing driver runs under the lock. Consul maps its nonzero exit to 2.
touch "$tmp/driver-fail"
expect_status 2 run test --force
expect_calls 'driver prepare'
echo "Consul exclusion, timeout and child failure passed for $core"

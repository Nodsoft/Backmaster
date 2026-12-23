#!/usr/bin/env bash
# Installs packages only on a disposable GitHub-hosted runner.
set -Eeuo pipefail
[[ ${GITHUB_ACTIONS:-} == true && ${RUNNER_ENVIRONMENT:-} == github-hosted ]] || exit 64
[[ ! -e /etc/backmaster && ! -e /usr/bin/backmaster ]] || exit 1
export BACKMASTER_BIN=/usr/bin/backmaster
# shellcheck source=tests/contract/setup.bash
source tests/contract/setup.bash
export PATH=${PATH#*:}
curl -fsSL https://apt.releases.hashicorp.com/gpg | gpg --dearmor >"$tmp/hashicorp.gpg"
sudo install -m644 "$tmp/hashicorp.gpg" /usr/share/keyrings/backmaster-test.gpg
echo "deb [signed-by=/usr/share/keyrings/backmaster-test.gpg] https://apt.releases.hashicorp.com $(lsb_release -cs) main" |
    sudo tee /etc/apt/sources.list.d/backmaster-test.list
sudo apt-get update
sudo apt-get install -y consul postgresql postgresql-client libpq-dev rclone jq zip zstd

for mode in bash go; do
    version=0.1.1
    if [[ $mode == go ]]; then version=0.1.2; fi
    CORE_DEFAULT=$mode OUT_DIR="$tmp/$mode" VERSION="$version" ./packaging/build-deb.sh
done
# Exercise the old Architecture: all -> native package transition.
legacy="$tmp/legacy"
old=("$tmp/bash"/backmaster-core_*.deb)
dpkg-deb -R "${old[0]}" "$legacy"
sed -i 's/^Architecture:.*/Architecture: all/' "$legacy/DEBIAN/control"
rm "$legacy/usr/bin/"backmaster{,-go}
mv "$legacy/usr/lib/backmaster/compat/backmaster-bash" "$legacy/usr/bin/backmaster"
dpkg-deb --root-owner-group -b "$legacy" "$tmp/bash/backmaster-core_0.1.1_all.deb"
rm "${old[0]}"

install_set() {
    sudo apt-get -y --allow-downgrades install "$tmp/$1"/{backmaster_,backmaster-core_,backmaster-driver-postgres_,backmaster-exporter-rclone_}*.deb
    systemctl cat backmaster@migration.service | grep -F 'ExecStart=/usr/bin/backmaster run %i' >/dev/null
}
install_set bash
test "$(backmaster --version)" = 'backmaster 0.1.1'
sed 's/^INSTANCE_NAME=test$/INSTANCE_NAME=migration/' "$config" >"$tmp/migration.env"
sudo install -m644 "$tmp/migration.env" /etc/backmaster/instances.d/migration.env
install_set go
E2E_INSTALL_ROOT=/usr/lib/backmaster OTHER_BIN=/usr/lib/backmaster/compat/backmaster-bash \
    RESTORE_BIN="$BACKMASTER_BIN" bash tests/e2e/run.bash
test "$(backmaster --version)" = 'backmaster 0.1.2'
cmp "$tmp/migration.env" /etc/backmaster/instances.d/migration.env
# Exercise actual unit identity, filesystem sandbox and StateDirectory.
sudo install -Dm755 "$fixtures/driver" /usr/lib/backmaster/drivers/fake/driver
sudo install -Dm755 "$fixtures/exporter" /usr/lib/backmaster/exporters/fake/exporter
sudo install -d -o backmaster -g backmaster /var/lib/backmaster/test
sed "s|$tmp|/var/lib/backmaster/test|g" "$config" | sudo tee /etc/backmaster/instances.d/test.env >/dev/null
sudo systemctl start backmaster-health@test.service
sudo grep -Fx 'exporter healthcheck' /var/lib/backmaster/test/calls

export PATH="$tmp/bin:$PATH"
echo BACKUP_NAME_SUFFIX_MODE=none >>"$config"
touch "$tmp/after-upload"
expect_status 1 run test --force
cp "$tmp"/staging/test/*.ready/manifest.json "$tmp/original"
expect_calls lock 'driver prepare' 'exporter publish'
export PATH=${PATH#*:}
install_set bash
cmp "$tmp/migration.env" /etc/backmaster/instances.d/migration.env
test "$(backmaster --version)" = 'backmaster 0.1.1'
export PATH="$tmp/bin:$PATH"
rm "$tmp/after-upload"
expect_status 0 run test --force
expect_calls lock 'exporter publish' 'exporter retain'
cmp "$tmp/original" "$tmp/remote/manifest.json"
(cd "$tmp/remote" && sha256sum -c checksums.sha256)
echo "Debian upgrade, systemd health and package rollback passed"

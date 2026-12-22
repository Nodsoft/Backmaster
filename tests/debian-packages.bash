#!/usr/bin/env bash
set -Eeuo pipefail

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
readonly ROOT
temporary="$(mktemp -d)"
readonly temporary
trap 'rm -rf -- "$temporary"' EXIT

readonly version="0.1.0-package-test"
arch=${ARCH:-$(dpkg --print-architecture)}
VERSION="$version" ARCH="$arch" OUT_DIR="$temporary/dist" PKGROOT="$temporary/pkgroot" \
    "$ROOT/packaging/build-deb.sh" >/dev/null

package_path() {
    local target=all
    if [[ $1 == backmaster-core || $1 == backmaster-driver-postgres ]]; then target=$arch; fi
    printf '%s/dist/%s_%s_%s.deb\n' "$temporary" "$1" "$version" "$target"
}
field() { dpkg-deb --field "$(package_path "$1")" "$2"; }
contents() { dpkg-deb --contents "$(package_path "$1")"; }

packages=(backmaster backmaster-core backmaster-driver-postgres \
    backmaster-exporter-rclone backmaster-exporter-azcopy)
for package in "${packages[@]}"; do
    [[ -f "$(package_path "$package")" ]] || { echo "missing package: $package" >&2; exit 1; }
    [[ "$(field "$package" Version)" == "$version" ]]
done

[[ "$(field backmaster-core Architecture)" == "$arch" ]]
[[ "$(field backmaster-driver-postgres Architecture)" == "$arch" ]]
for pkg in backmaster backmaster-exporter-{rclone,azcopy}; do
    [[ "$(field "$pkg" Architecture)" == all ]]
done

[[ "$(field backmaster Depends)" == \
    "backmaster-core (= $version), backmaster-driver-postgres (= $version), backmaster-exporter-rclone (= $version)" ]]
[[ "$(field backmaster-driver-postgres Depends)" == *"backmaster-core (= $version)"* ]]
[[ "$(field backmaster-exporter-rclone Depends)" == *"backmaster-core (= $version)"* ]]
[[ "$(field backmaster-exporter-azcopy Depends)" == *"backmaster-core (= $version)"* ]]
[[ "$(field backmaster-exporter-azcopy Depends)" == *"azcopy"* ]]
for dependency in gzip tar xz-utils zip zstd; do
    [[ "$(field backmaster-core Depends)" == *"$dependency"* ]] || {
        echo "backmaster-core is missing archive dependency: $dependency" >&2
        exit 1
    }
done
[[ "$(field backmaster-core Replaces)" == "backmaster (<< $version)" ]]
[[ "$(field backmaster-driver-postgres Replaces)" == "backmaster (<< $version)" ]]
[[ "$(field backmaster-exporter-rclone Replaces)" == "backmaster (<< $version)" ]]

contents backmaster-core | grep '/usr/bin/backmaster\( -> .*\)\?$' >/dev/null
for unit in backmaster@.service backmaster-health@.service; do
    contents backmaster-core | grep -F "/usr/lib/systemd/system/$unit.d/10-hardening.conf" >/dev/null
done
contents backmaster-core | grep '/usr/share/doc/backmaster-core/guides/installation.md$' >/dev/null
contents backmaster-core | grep '/usr/share/doc/backmaster-core/guides/configuration.md$' >/dev/null
contents backmaster-core | grep '/usr/share/doc/backmaster-core/guides/secrets.md$' >/dev/null
contents backmaster-core | grep '/usr/share/doc/backmaster-core/guides/systemd.md$' >/dev/null
contents backmaster-core | grep '/usr/share/doc/backmaster-core/guides/operations.md$' >/dev/null
contents backmaster-core | grep '/usr/share/doc/backmaster-core/guides/troubleshooting.md$' >/dev/null
contents backmaster-core | grep '/usr/share/doc/backmaster-core/drivers/index.md$' >/dev/null
contents backmaster-core | grep '/usr/share/doc/backmaster-core/exporters/index.md$' >/dev/null
if contents backmaster-core | grep '/usr/lib/backmaster/drivers/postgres/driver$' >/dev/null; then
    echo "backmaster-core unexpectedly contains the PostgreSQL driver" >&2
    exit 1
fi
if contents backmaster-core | grep '/usr/lib/backmaster/exporters/rclone/exporter$' >/dev/null; then
    echo "backmaster-core unexpectedly contains the rclone exporter" >&2
    exit 1
fi
if contents backmaster-core | grep '/usr/lib/backmaster/exporters/azcopy/exporter$' >/dev/null; then
    echo "backmaster-core unexpectedly contains the AzCopy exporter" >&2
    exit 1
fi
contents backmaster-driver-postgres | grep '/usr/lib/backmaster/drivers/postgres/driver$' >/dev/null
contents backmaster-driver-postgres | grep '/usr/share/doc/backmaster-driver-postgres/drivers/postgresql.md$' >/dev/null
contents backmaster-driver-postgres | grep '/usr/share/doc/backmaster-driver-postgres/guides/postgres-restore.md$' >/dev/null
if contents backmaster-driver-postgres | grep '/usr/bin/backmaster\( -> .*\)\?$' >/dev/null; then
    echo "backmaster-driver-postgres unexpectedly contains the core CLI" >&2
    exit 1
fi
contents backmaster-exporter-rclone | grep '/usr/lib/backmaster/exporters/rclone/exporter$' >/dev/null
contents backmaster-exporter-rclone | grep '/usr/share/doc/backmaster-exporter-rclone/exporters/rclone.md$' >/dev/null
if contents backmaster-exporter-rclone | grep '/usr/bin/backmaster\( -> .*\)\?$' >/dev/null; then
    echo "backmaster-exporter-rclone unexpectedly contains the core CLI" >&2
    exit 1
fi
if contents backmaster-exporter-rclone | grep '/azcopy' >/dev/null; then
    echo "backmaster-exporter-rclone unexpectedly contains AzCopy files" >&2
    exit 1
fi
contents backmaster-exporter-azcopy | grep '/usr/lib/backmaster/exporters/azcopy/exporter$' >/dev/null
contents backmaster-exporter-azcopy | grep '/usr/share/doc/backmaster-exporter-azcopy/exporters/azcopy.md$' >/dev/null
contents backmaster-exporter-azcopy | grep '/azcopy.env.example$' >/dev/null
contents backmaster-exporter-azcopy | grep '/azcopy.secrets.env.example$' >/dev/null
if contents backmaster-exporter-azcopy | grep '/usr/bin/backmaster\( -> .*\)\?$' >/dev/null; then
    echo "backmaster-exporter-azcopy unexpectedly contains the core CLI" >&2
    exit 1
fi
if contents backmaster-exporter-azcopy | grep '/rclone' >/dev/null; then
    echo "backmaster-exporter-azcopy unexpectedly contains rclone files" >&2
    exit 1
fi

extract_root="$temporary/extracted"
mkdir -p "$extract_root"
for package in "${packages[@]}"; do
    dpkg-deb --extract "$(package_path "$package")" "$extract_root"
done
core_docs="$extract_root/usr/share/doc/backmaster-core"
guides="$core_docs/guides"
for doc in "$core_docs/README.md" "$core_docs/protocol/v1/README.md"; do
    grep -oE '\]\([^)#]*\.md[)#]' "$doc" | while IFS= read -r link; do
        path=${link:2:${#link}-3}
        [[ -s "$(dirname "$doc")/$path" ]] || {
            echo "Missing installed documentation linked from $doc: $path" >&2
            exit 1
        }
    done
done
restore_link="../../backmaster-driver-postgres/guides/postgres-restore.md"
grep -Fq "($restore_link)" "$guides/go-migration.md"
cmp "$guides/$restore_link" "$ROOT/docs/guides/postgres-restore.md"
for unit in backmaster@.service backmaster-health@.service; do
    cmp "$ROOT/systemd/hardening.conf" \
        "$extract_root/usr/lib/systemd/system/$unit.d/10-hardening.conf"
done
for exe in bin/backmaster bin/backmaster-go lib/backmaster/compat/backmaster-bash; do
    [[ "$("$extract_root/usr/$exe" --version)" == "backmaster $version" ]]
done
if [[ ${CORE_DEFAULT:-bash} == go ]]; then
    [[ ! -L "$extract_root/usr/bin/backmaster" ]]
else
    cmp "$extract_root/usr/bin/backmaster" "$extract_root/usr/lib/backmaster/compat/backmaster-bash"
fi
BACKMASTER_BIN="$extract_root/usr/bin/backmaster" OTHER_BIN="$extract_root/usr/lib/backmaster/compat/backmaster-bash" \
    bash "$ROOT/tests/recovery/run.bash"

echo "Debian package split tests passed"

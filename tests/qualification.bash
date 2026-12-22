#!/usr/bin/env bash
# Save only drill summaries. Keep database and provider diagnostics out of artifacts.
set -Eeuo pipefail
export E2E_FULL=1
exporter=${E2E_EXPORTER:-rclone}
mkdir -p dist
report="dist/qualification-$exporter.txt"
{
    printf 'commit=%s arch=%s exporter=%s\n' "$(git rev-parse HEAD)" "$(dpkg --print-architecture)" "$exporter"
    go version
    pg_config --version
    consul version | sed -n '1p'
    sha256sum bin/backmaster dist/backmaster-go drivers/*/driver exporters/*/exporter
} >"$report"
for core in "$PWD/dist/backmaster-go" "$PWD/bin/backmaster"; do
    other="$PWD/bin/backmaster"
    if [[ $core == "$other" ]]; then other="$PWD/dist/backmaster-go"; fi
    printf 'producer=%s version=%s\n' "$core" "$("$core" --version)" >>"$report"
    if [[ $exporter == rclone ]]; then export OTHER_BIN="$other"; fi
    start=$SECONDS
    BACKMASTER_BIN="$core" bash tests/e2e/run.bash | grep '^Restored ' | tee -a "$report"
    printf 'passed duration_seconds=%d\n' "$((SECONDS-start))" >>"$report"
done

#!/usr/bin/env bash
# Keep in step with the MongoDB driver's Ubuntu integration environment.
set -euo pipefail
: "${RUNNER_TEMP:?}" "${GITHUB_PATH:?}"
dir="$RUNNER_TEMP/mongodb-tools"
mkdir -p "$dir"
curl -fsSL --retry 3 https://fastdl.mongodb.org/tools/db/mongodb-database-tools-ubuntu2404-x86_64-100.15.0.tgz -o "$RUNNER_TEMP/tools.tgz"
curl -fsSL --retry 3 https://downloads.mongodb.com/compass/mongosh-2.5.10-linux-x64.tgz -o "$RUNNER_TEMP/shell.tgz"
curl -fsSL --retry 3 https://fastdl.mongodb.org/linux/mongodb-linux-x86_64-ubuntu2404-8.0.12.tgz -o "$RUNNER_TEMP/server.tgz"
for archive in tools shell server; do
    tar -xzf "$RUNNER_TEMP/$archive.tgz" -C "$dir" --strip-components=1 --no-same-owner
done
echo "$dir/bin" >>"$GITHUB_PATH"

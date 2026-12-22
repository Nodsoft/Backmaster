#!/usr/bin/env bash
# GitHub-hosted Ubuntu workers only.
set -euo pipefail
version=1.21.5
arch=$(dpkg --print-architecture)
artifact=consul_${version}_linux_${arch}.zip
base=https://releases.hashicorp.com/consul/$version
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
cd "$work"
curl --fail --silent --show-error --retry 3 -O "$base/$artifact"
curl --fail --silent --show-error --retry 3 "$base/consul_${version}_SHA256SUMS" |
    grep -F " $artifact" | sha256sum -c
unzip -q "$artifact" consul
sudo install -m755 consul /usr/local/bin/consul

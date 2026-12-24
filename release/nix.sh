#!/usr/bin/env bash
# Writes the flake of a release, such as v1.2.3, into a new directory, after
# verifying that publish.yaml built what it downloads.
set -euo pipefail
tag=$1 out=$2
repo=golyze/golyze
if [[ ! $tag =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "unexpected tag: $tag" >&2
  exit 1
fi
dir=$(mktemp -d)
gh release download "$tag" --repo "$repo" --pattern checksums.txt --dir "$dir"
gh attestation verify "$dir/checksums.txt" --repo "$repo" --signer-workflow "$repo/.github/workflows/publish.yaml" \
  --source-ref "refs/tags/$tag" --deny-self-hosted-runners
mkdir "$out"
cp "$(dirname "$0")"/nix/{flake.nix,flake.lock,README.md} "$out"
jq -Rn --arg version "${tag#v}" '
  [inputs | capture("^(?<sha256>[0-9a-f]{64}) [ *](?<name>\\S+)$") | {(.name): .sha256}] | add as $sums
  | {
      "aarch64-darwin": "golyze_darwin_arm64.tar.gz",
      "aarch64-linux": "golyze_linux_arm64.tar.gz",
      "x86_64-darwin": "golyze_darwin_amd64.tar.gz",
      "x86_64-linux": "golyze_linux_amd64.tar.gz",
    }
  | map_values({name: ., sha256: ($sums[.] // error("no checksum of \(.)"))})
  | {version: $version, archives: .}
' "$dir/checksums.txt" > "$out/release.json"

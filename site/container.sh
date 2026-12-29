#!/usr/bin/env bash
# Runs a shell command in a copy of this directory, with pnpm and the packages
# of the site installed: site/container.sh <command>
#
# A run on main has a token that writes the caches other workflows restore, and
# a package could take it from the runner. A container gets the checkout and
# hands back its output, in which the runner looks for no commands.
set -euo pipefail
cd "$(dirname "$0")/.."

image=node:26.15.1-slim@sha256:a74d637856659a6f5bb7e8e815a0c9c0be1901711ae0d0279c1e8a53e8d0c27e
# Node.js no longer brings Corepack along. Renovate updates both values together.
corepack_version=v0.37.0
corepack_sha256=6d6d915f2ff791d251248003ba839842735be525adec278f7058755c51f5ef60

stop=$(openssl rand -hex 16)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"; echo "::$stop::" >&2' EXIT
echo "::stop-commands::$stop" >&2

curl -fsSL --retry 3 -o "$tmp/corepack.tgz" "https://github.com/nodejs/corepack/releases/download/$corepack_version/corepack.tgz"
echo "$corepack_sha256  $tmp/corepack.tgz" | shasum -a 256 -c - >&2
chmod 644 "$tmp/corepack.tgz"

docker run --rm --init --user 1000:1000 --cap-drop ALL --security-opt no-new-privileges \
  --volume "$PWD:/golyze:ro" --volume "$tmp/corepack.tgz:/corepack.tgz:ro" --env HOME=/tmp/home --env CI=true \
  --env CLOUDFLARE_API_TOKEN --env CLOUDFLARE_ACCOUNT_ID --env WRANGLER_SEND_METRICS=false \
  "$image" \
  sh -euc "mkdir ~ ~/corepack && tar -xzf /corepack.tgz -C ~/corepack && cp -R /golyze/README.md /golyze/docs /golyze/site ~ && cd ~/site && pnpm() { node ~/corepack/package/dist/corepack.js pnpm \"\$@\"; } && pnpm install --frozen-lockfile >&2 && $1"

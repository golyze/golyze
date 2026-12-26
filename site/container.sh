#!/usr/bin/env bash
# Runs a shell command in a copy of this directory, with pnpm and the packages
# of the site installed: site/container.sh <command>
#
# A run on main has a token that writes the caches other workflows restore, and
# a package could take it from the runner. A container gets the checkout and
# hands back its output, in which the runner looks for no commands.
set -euo pipefail
cd "$(dirname "$0")/.."

image=node:24.24.0-slim@sha256:57701ab7c5e907b8a28c043c4ae5dad66156fc2016bc05602f07d688cf2c0202

stop=$(openssl rand -hex 16)
trap 'echo "::$stop::" >&2' EXIT
echo "::stop-commands::$stop" >&2

docker run --rm --init --user 1000:1000 --cap-drop ALL --security-opt no-new-privileges \
  --volume "$PWD:/golyze:ro" --env HOME=/tmp/home --env CI=true \
  --env CLOUDFLARE_API_TOKEN --env CLOUDFLARE_ACCOUNT_ID --env WRANGLER_SEND_METRICS=false \
  "$image" \
  sh -euc "mkdir ~ && cp -R /golyze/README.md /golyze/docs /golyze/site ~ && cd ~/site && pnpm() { corepack pnpm \"\$@\"; } && pnpm install --frozen-lockfile >&2 && $1"

#!/usr/bin/env bash
# Runs a shell command in a copy of this directory, with the packages of npm
# installed: site/container.sh <command> [argument...]
#
# A run on main has a token that writes the caches other workflows restore, and
# a package could take it from the runner. A container gets the checkout and
# hands back its output, in which the runner looks for no commands.
set -euo pipefail
cd "$(dirname "$0")/.."

stop=$(openssl rand -hex 16)
trap 'echo "::$stop::" >&2' EXIT
echo "::stop-commands::$stop" >&2

command=$1
shift
docker run --rm --init --user 1000:1000 --cap-drop ALL --security-opt no-new-privileges \
  --volume "$PWD:/golyze:ro" --env HOME=/tmp/home --env CI=true \
  --env CLOUDFLARE_API_TOKEN --env CLOUDFLARE_ACCOUNT_ID \
  "node:$(cat site/.node-version)-slim" \
  sh -euc "mkdir ~ && cp -R /golyze/docs /golyze/site ~ && cd ~/site && npm ci --ignore-scripts >&2 && $command" site "$@"

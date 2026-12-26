#!/usr/bin/env bash
# Times a run without any cache, as it is and with a kit, on the machine of the job.
set -euo pipefail
repo=$1
export GOTOOLCHAIN=go1.27.5 CGO_ENABLED=0 GOFLAGS=-buildvcs=false
cd /tmp/w/golyze; go version; nproc; lscpu | grep 'Model name'
mkdir -p /tmp/w/bin /tmp/w/corpus /tmp/w/seed
go build -o /tmp/w/bin/golyze ./cmd/golyze
go build -o /tmp/w/bin/mkkit ./internal/worker/mkkit
go build -o /tmp/w/bin/mkpack ./internal/worker/mkpack
cp exp/seed-main.go.txt /tmp/w/seed/main.go
printf 'module golyze.local/worker\n\ngo 1.27\n' > /tmp/w/seed/go.mod
printf 'go 1.27\n\nuse (\n\t"/tmp/w/seed"\n\t"/tmp/w/golyze"\n)\n' > /tmp/w/seed/go.work
bash exp/kit.sh
/tmp/w/bin/mkpack /tmp/w/kit /tmp/w/kit.zip; ls -l /tmp/w/kit.zip
url=$(jq -r --arg n "$repo" '.repos[]|select(.name==$n)|.url' bench/corpus.json); rev=$(jq -r --arg n "$repo" '.repos[]|select(.name==$n)|.rev' bench/corpus.json)
git init -q "/tmp/w/corpus/$repo"; cd "/tmp/w/corpus/$repo"; git remote add origin "$url"; git fetch -q --depth 1 origin "$rev"; git checkout -q FETCH_HEAD; go mod download
python3 /tmp/w/golyze/exp/mk.py "/tmp/w/corpus/$repo" real100
(cd .golyze/rules && go mod download)
cd /tmp/w/golyze/exp; export GOL=/tmp/w/bin/golyze
for _ in 1 2 3; do
  python3 t.py base "$repo" --fresh -v
  GOLYZE_EXPERIMENT_KIT=/tmp/w/kit.zip python3 t.py kit "$repo" --fresh -v
  cmp "/tmp/w/out.base.$repo" "/tmp/w/out.kit.$repo" && echo SAME
done
# How long a release asset takes: the two archives of golyze v0.0.5 for the speed of
# small ones, and Go's own, of a size like the kit's.
asset=$(curl -s https://api.github.com/repos/actions/go-versions/releases/latest | jq -r '.assets[]|select(.name|test("linux-(24.04-)?x64"))|.browser_download_url' | head -1)
for _ in 1 2 3; do curl -sL -o /tmp/asset -w "asset %{size_download} bytes in %{time_total}s\n" "$asset"; done

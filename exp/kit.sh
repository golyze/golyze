cd /tmp/w/seed; export GOWORK=/tmp/w/seed/go.work GOFLAGS=-mod=readonly CGO_ENABLED=0 GOCACHE=/tmp/w/gseed; F="-trimpath -pgo=/tmp/w/golyze/cmd/golyze/default.pgo -gcflags=all=-dwarf=false"
rm -rf /tmp/w/kit; mkdir /tmp/w/kit; /tmp/w/bin/mkkit /tmp/w/kit golyze.local/worker $F && du -sh /tmp/w/kit && ls /tmp/w/kit/pkg | wc -l

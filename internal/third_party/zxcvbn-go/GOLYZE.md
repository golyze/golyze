# zxcvbn-go (copy)

A copy of github.com/ccojocar/zxcvbn-go (MIT, see LICENSE.txt),
used by gosec's G101. The frequency lists and matchers load on first use
instead of in `init`: decoding them took 12ms at the start of every golyze
run, including runs that never reach gosec. The size and average degree
of the qwerty graph are computed once, where upstream decoded the graph
from its gzipped JSON for every spatial match (1GB of allocation in five
repositories). Tests and the test app are left out.

The version, and the files that differ from upstream, are in
[copies.yaml](../../upstream/copies.yaml).

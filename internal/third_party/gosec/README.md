# gosec

Copies of parts of `github.com/securego/gosec/v2` (Apache-2.0, see
LICENSE.txt) that golyze's gosec run loads in place of the upstream ones.
The rest of gosec is used as it is.

The version, and the files that differ from upstream, are in
[copies.yaml](../../upstream/copies.yaml).

| Copy | Change | Why the output stays the same |
|---|---|---|
| rule G116 (`trojansource.go`) | the file's bytes are scanned for the UTF-8 encodings of the bidirectional control characters, where upstream decoded every rune of the file and looked it up in a map | each character is 0xE2 and two bytes, and 0xE2 begins a sequence wherever it appears, so the bytes are there exactly when the decoding holds the character |
| the taint analyzers G120 and G701 to G710 (`taint`) | the class hierarchy call graph of the package's program is built when the analysis first reads it, where upstream built it for every package that calls a sink, and a third of them never read it | the graph is gosec's shared one, built by the same call; the configurations and rules are gosec's own |

The entropy check of rule G101 runs on golyze's copy of zxcvbn-go
(`../zxcvbn-go`), which computes the size and degree of the qwerty graph
once.

`go test ./internal/third_party/gosec/...` compares the byte scan with
upstream's decoding on random input and runs gosec's own samples of G116
and of every taint analyzer against the copies. Update a copy by taking the
upstream file again and reapplying the lines marked `golyze:`.

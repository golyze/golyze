package pattern

import _ "embed"

// Template is the rule file that `golyze rule new` writes: a rule that passes
// its examples as it is, with comments that name the optional keys.
//
//go:embed template.yaml
var Template []byte

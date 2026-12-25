// Package detects tells whether what a repository's own rule detects changed: it
// makes a hash of everything that decides it. The baseline has the hashes that a
// person accepted.
package detects

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"github.com/golyze/golyze/internal/premise"
)

// digits is the length of a hash. With 8, as few as a reader needs to tell two
// apart, a rule with a wanted hash is found within minutes.
const digits = 16

// Premise returns the hash of a premise that a configuration gives a rule.
func Premise(p *premise.Premise) string { return sum("premise", p.String()) }

func sum(parts ...string) string {
	return hex.EncodeToString([]byte(sumOf(parts...)))[:digits]
}

func sumOf(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		fmt.Fprintf(h, "%d\x00%s", len(p), p)
	}
	return string(h.Sum(nil))
}

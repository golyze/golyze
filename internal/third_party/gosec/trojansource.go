// Package gosec holds copies of gosec's rules (github.com/securego/gosec/v2,
// v2.30.0, Apache-2.0, see LICENSE.txt) that golyze loads in place of the
// upstream ones; see README.md for the changes.
package gosec

import (
	"bytes"
	"go/ast"
	"os"

	"github.com/securego/gosec/v2"
	"github.com/securego/gosec/v2/issue"
)

type trojanSource struct {
	issue.MetaData
}

func (r *trojanSource) Match(node ast.Node, c *gosec.Context) (*issue.Issue, error) {
	if file, ok := node.(*ast.File); ok {
		fobj := c.FileSet.File(file.Pos())
		if fobj == nil {
			return nil, nil
		}

		content, err := os.ReadFile(fobj.Name())
		if err != nil {
			return nil, nil
		}

		if containsBidi(content) {
			return c.NewIssue(node, r.ID(), r.What, r.Severity, r.Confidence), nil
		}
	}

	return nil, nil
}

// containsBidi reports whether the UTF-8 decoding of b holds one of the
// bidirectional control characters upstream looked up in a map for every
// rune of the file. Each is encoded as 0xE2 and two bytes, and 0xE2 starts
// a sequence wherever it appears, so their bytes decode to them anywhere.
func containsBidi(b []byte) bool {
	for {
		i := bytes.IndexByte(b, 0xE2)
		if i < 0 || i+2 >= len(b) {
			return false
		}
		c1, c2 := b[i+1], b[i+2]
		switch {
		case c1 == 0x80 && (c2 == 0x8E || c2 == 0x8F || 0xAA <= c2 && c2 <= 0xAE): // U+200E, U+200F, U+202A to U+202E
			return true
		case c1 == 0x81 && 0xA6 <= c2 && c2 <= 0xA9: // U+2066 to U+2069
			return true
		}
		b = b[i+1:]
	}
}

// NewTrojanSource is gosec's rule G116.
func NewTrojanSource(id string, _ gosec.Config) (gosec.Rule, []ast.Node) {
	return &trojanSource{
		MetaData: issue.NewMetaData(id, "Potential Trojan Source vulnerability via use of bidirectional text control characters", issue.High, issue.Medium),
	}, []ast.Node{(*ast.File)(nil)}
}

// Package yamldoc tells whether a file that is read as one YAML document has
// more.
package yamldoc

import (
	"errors"
	"io"

	"gopkg.in/yaml.v3"
)

// Second reads what follows the document that dec has decoded, and returns the
// line of the next one that says something, or 0 when there is none. A trailing
// `---` or a document of comments says nothing. An error is one of the syntax.
func Second(dec *yaml.Decoder) (int, error) {
	for {
		var doc yaml.Node
		if err := dec.Decode(&doc); errors.Is(err, io.EOF) {
			return 0, nil
		} else if err != nil {
			return 0, err
		}
		if len(doc.Content) > 0 && doc.Content[0].ShortTag() != "!!null" {
			return doc.Content[0].Line, nil
		}
	}
}

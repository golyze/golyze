// Package yamldoc reads the YAML that people write, such as .golyze.yaml and the
// files of the baseline. It stands before gopkg.in/yaml.v3, which panics on some
// documents and names the wrong line for many mistakes.
package yamldoc

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"sync"

	"gopkg.in/yaml.v3"
)

// Decoder reads the documents of a file.
type Decoder struct {
	data []byte
	docs *yaml.Decoder
}

// NewDecoder returns a decoder for the content of a file.
func NewDecoder(data []byte) *Decoder {
	d := &Decoder{data, yaml.NewDecoder(bytes.NewReader(data))}
	d.docs.KnownFields(true)
	return d
}

// Tree returns the next document, which is safe to decode, or io.EOF.
func (d *Decoder) Tree() (*yaml.Node, error) {
	var doc yaml.Node
	if err := d.docs.Decode(&doc); errors.Is(err, io.EOF) {
		return nil, err
	} else if err != nil {
		return nil, located(d.data, err)
	}
	return &doc, checkKeys(&doc)
}

// Decode decodes the first document into v, which has to have all of its keys. It
// returns io.EOF when there is none.
func (d *Decoder) Decode(v any) error {
	// Every run reads its configuration here, and the library checks for unknown keys only
	// without a tree. So the file is read for one too only where the library could panic,
	// which takes a merge key, and for a better error.
	if bytes.Contains(d.data, []byte("<<")) {
		if _, err := NewDecoder(d.data).Tree(); err != nil {
			return err
		}
	}
	err := d.docs.Decode(v)
	if err != nil {
		if _, better := NewDecoder(d.data).Tree(); better != nil {
			return better
		}
	}
	return err
}

// Second reads what follows the document that d has read, and returns the line of
// the next one that says something, or 0 when there is none. A trailing `---` or a
// document of comments says nothing. An error is one of the syntax.
func (d *Decoder) Second() (int, error) {
	for {
		doc, err := d.Tree()
		if errors.Is(err, io.EOF) {
			return 0, nil
		} else if doc == nil {
			return 0, err
		}
		if len(doc.Content) > 0 && doc.Content[0].ShortTag() != "!!null" {
			return doc.Content[0].Line, nil
		}
	}
}

// Unmarshal decodes the first document of data into v, which can lack some of its
// keys. Without a document, v stays as it is.
func Unmarshal(data []byte, v any) error {
	doc, err := NewDecoder(data).Tree()
	if errors.Is(err, io.EOF) {
		return nil
	} else if err != nil {
		return err
	}
	return doc.Decode(v)
}

// checkKeys returns an error for a mapping or a list as a key. golyze has no use for
// one, and beside a merge key the library panics on it.
func checkKeys(n *yaml.Node) error {
	for i, c := range n.Content {
		if n.Kind == yaml.MappingNode && i%2 == 0 {
			key := c
			for key.Kind == yaml.AliasNode {
				key = key.Alias
			}
			if key.Kind != yaml.ScalarNode {
				return fmt.Errorf("line %d: a mapping or a list cannot be a key", c.Line)
			}
		}
		if err := checkKeys(c); err != nil {
			return err
		}
	}
	return nil
}

// expression compiles one when it is first needed: only a syntax error needs those here,
// and every run would pay for them.
func expression(s string) func() *regexp.Regexp {
	return sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(s) })
}

var (
	message = expression(`(?s)^yaml: (?:line (\d+): )?(.*)$`)
	// fromZero has the mistakes that the library's parser finds, whose lines it counts
	// from 0. It counts those of its scanner from 1.
	fromZero = expression(`^(did not find expected (<document start>|node content|',' or .*)|found (undefined tag handle|duplicate %(YAML|TAG) directive|incompatible YAML document))$`)
	// around has those for which it names the line where the mapping, list or text
	// around the mistake starts.
	around = expression(`^(did not find expected (key|'-' indicator)|found a tab character that violates indentation)$`)
)

// located returns a syntax error of data with the line of the mistake.
func located(data []byte, err error) error {
	m := message().FindStringSubmatch(err.Error())
	if m == nil {
		return err
	}
	line, _ := strconv.Atoi(m[1])
	switch {
	case line == 0 || around().MatchString(m[2]):
		line = firstWith(m[2], bytes.SplitAfter(data, []byte("\n")))
	case fromZero().MatchString(m[2]):
		// What is not closed is missed behind the last line.
		line = min(line+1, 1+bytes.Count(bytes.TrimRight(data, "\r\n"), []byte("\n")))
	}
	return fmt.Errorf("yaml: line %d: %s", line, m[2])
}

// firstWith returns the first line with which lines have a syntax error, which all of them
// together have.
func firstWith(text string, lines [][]byte) int {
	has := func(i int) bool { return i == len(lines)-1 || syntaxError(bytes.Join(lines[:i+1], nil)) == text }
	// A quote that the next lines close hides a mistake before it, so that a bisection can
	// name a later line. In a longer file, though, looking at each line takes seconds.
	if len(lines) > 300 {
		return 1 + sort.Search(len(lines)-1, has)
	}
	i := 0
	for !has(i) {
		i++
	}
	return i + 1
}

// syntaxError returns the text of the first syntax error, without its line.
func syntaxError(data []byte) string {
	for dec := yaml.NewDecoder(bytes.NewReader(data)); ; {
		if err := dec.Decode(new(yaml.Node)); errors.Is(err, io.EOF) {
			return ""
		} else if err != nil {
			if m := message().FindStringSubmatch(err.Error()); m != nil {
				return m[2]
			}
			return err.Error()
		}
	}
}

// Package header reads the start of a file that is not Go source, as far
// as an analyzer looks into it.
package header

import (
	"bytes"
	"go/token"
	"io"
	"os"

	"golang.org/x/tools/go/analysis"
)

// Read returns the start of the file, up to the offset stop returns for
// the complete lines read so far, and a token.File of that length, which
// the analyzer reports positions in; stop returns -1 to read on. Upstream
// reads the whole file and computes its lines, which took buildtag and
// directive 33ms each on go-sqlite3, whose package holds a 9.8MB C file of
// which they read the license comment. It reads with os.Open, since
// golyze's passes read with os.ReadFile.
func Read(pass *analysis.Pass, filename string, stop func(text string) int) ([]byte, *token.File, error) {
	f, err := os.Open(filename)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	var content []byte
	chunk := make([]byte, 32<<10)
	for {
		n, err := f.Read(chunk)
		content = append(content, chunk[:n]...)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, err
		}
		if complete := bytes.LastIndexByte(content, '\n'); complete >= 0 {
			if end := stop(string(content[:complete+1])); end >= 0 {
				content = content[:end]
				break
			}
		}
	}
	tf := pass.Fset.AddFile(filename, -1, len(content))
	tf.SetLinesForContent(content)
	return content, tf, nil
}

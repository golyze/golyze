package baseline

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/escape"
)

const feedbackDir = "feedback"

// Judgment is whether a finding was useful, as `golyze feedback` records it in a
// file of its own under .golyze/feedback/. It changes neither the result of a run
// nor the allowance, so no run reads it.
type Judgment struct {
	Rule string `yaml:"rule"`
	// Detects is what a rule of the repository detected, as for approvals. A
	// built-in rule has the golyze version instead, which ends no judgment.
	Detects string `yaml:"detects,omitempty"`
	Golyze  string `yaml:"golyze,omitempty"`
	// Options are those of the rule that .golyze.yaml had for the file.
	Options map[string]any `yaml:"options"`
	Useful  bool           `yaml:"useful"`
	// Sampled: `golyze rule sample` had picked the finding.
	Sampled bool   `yaml:"sampled"`
	Entry   string `yaml:"entry"`
	// At is the file, from the module root, and the line.
	At   string `yaml:"at"`
	Code string `yaml:"code"`
	// Nth and Of tell apart findings with the same code in one declaration: how
	// many of them come before this one, and how many there are when there are
	// several. While there are as many, lines that move keep the position.
	Nth    int    `yaml:"nth,omitempty"`
	Of     int    `yaml:"of,omitempty"`
	Reason string `yaml:"reason,omitempty"`
	// Path is the file that it was read from.
	Path string `yaml:"-"`
}

// Place takes At apart.
func (j Judgment) Place() (file string, line int) {
	at := strings.LastIndex(j.At, ":")
	if at < 0 {
		return j.At, 0
	}
	line, _ = strconv.Atoi(j.At[at+1:])
	return j.At[:at], line
}

// Format writes the file of a judgment.
func (j Judgment) Format() ([]byte, error) {
	var b bytes.Buffer
	b.WriteString("# A judgment of a finding, as `golyze feedback` records it.\n")
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(j); err != nil {
		return nil, printable(err)
	}
	if err := enc.Close(); err != nil {
		return nil, printable(err)
	}
	// What cannot be read back would fail whoever reads the judgments.
	if _, err := parseJudgment(b.Bytes()); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func parseJudgment(data []byte) (Judgment, error) {
	var j Judgment
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	err := dec.Decode(&j)
	switch {
	case errors.Is(err, io.EOF):
		return j, errors.New("the file is empty")
	case err != nil:
		return j, errors.New(strings.Join(escape.Lines(err.Error()), " "))
	case j.Rule == "" || j.Entry == "" || j.At == "":
		return j, errors.New("a judgment has rule, entry and at")
	case j.Nth < 0 || j.Of < 0 || j.Nth >= max(j.Of, 1):
		return j, errors.New("nth is the position among the findings that of counts, from 0")
	case !j.Useful && strings.TrimSpace(j.Reason) == "":
		return j, errors.New("a judgment that a finding is not useful has a reason")
	}
	if _, err := ParseEntry(j.Entry); err != nil {
		return j, err
	}
	return j, nil
}

// AddJudgment writes a new file for a judgment in the module in root, and returns
// its path.
func AddJudgment(root string, j Judgment) (string, error) {
	data, err := j.Format()
	if err != nil {
		return "", err
	}
	path, err := createIn(root, feedbackDir, data)
	if err != nil {
		return "", printable(err)
	}
	return path, nil
}

// ReadJudgment reads the file of one.
func ReadJudgment(path string) (Judgment, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Judgment{}, printable(err)
	}
	j, err := parseJudgment(data)
	j.Path = path
	return j, err
}

// FeedbackDir is the directory of the judgments of the module in root.
func FeedbackDir(root string) string { return filepath.Join(root, dirName, feedbackDir) }

func isJudgment(name string) bool {
	return filepath.Ext(name) == extension && !strings.HasPrefix(name, ".")
}

// Within returns a judgment that the module in from recorded as one of the module in
// root, which is the same or below it. ok is false when the code is in another module:
// a directory can become one after its findings were judged.
func (j Judgment) Within(from, root string) (in Judgment, ok bool) {
	e, err := ParseEntry(j.Entry)
	if err != nil {
		return j, false
	}
	below, err := filepath.Rel(from, root)
	switch {
	case err != nil:
		return j, false
	case below == ".":
		return j, InModule(root, e.Dir)
	}
	rel := func(name string) (string, bool) {
		out, err := filepath.Rel(below, filepath.FromSlash(name))
		return filepath.ToSlash(out), err == nil && filepath.IsLocal(out)
	}
	dir, ok := rel(e.Dir)
	if !ok || !InModule(root, dir) {
		return j, false
	}
	e.Dir = dir
	j.Entry = e.String()
	// A //line directive can name a file outside the module, which keeps its name.
	file, line := j.Place()
	if name, ok := rel(file); ok {
		j.At = fmt.Sprintf("%s:%d", name, line)
	}
	return j, true
}

// JudgedIn returns the directory of the module whose FeedbackDir has the file of a
// judgment, and "" for any other file.
func JudgedIn(path string) string {
	module := filepath.Dir(filepath.Dir(filepath.Dir(path)))
	if !isJudgment(filepath.Base(path)) || filepath.Dir(path) != FeedbackDir(module) {
		return ""
	}
	return module
}

// JudgmentsIn reads files, by their paths, as Judgments does, for each JudgedIn. failed
// has the reason for each file that it cannot read.
func JudgmentsIn(files map[string][]byte) (read map[string][]Judgment, failed map[string]error) {
	read, failed = map[string][]Judgment{}, map[string]error{}
	for _, path := range slices.Sorted(maps.Keys(files)) {
		j, err := parseJudgment(files[path])
		if err != nil {
			failed[path] = err
			continue
		}
		j.Path = path
		read[JudgedIn(path)] = append(read[JudgedIn(path)], j)
	}
	return read, failed
}

// Judgments reads those of the module in root, in the order of their file names.
func Judgments(root string) ([]Judgment, error) {
	r := &Record{root: root}
	var files []string
	if err := r.list(FeedbackDir(root), false, isJudgment, &files); err != nil {
		return nil, printable(err)
	}
	if len(files) > 0 {
		if err := InPlace(root); err != nil {
			return nil, printable(err)
		}
	}
	out := make([]Judgment, 0, len(files))
	for _, path := range files {
		j, err := ReadJudgment(path)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", escape.Text(path), err)
		}
		out = append(out, j)
	}
	return out, nil
}

package changed

import (
	"bufio"
	"bytes"
	"fmt"
	"go/token"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/report"
)

// Sought is a finding of the working tree in code that the change wrote, with the entry
// that a module's baseline has for it, and how many findings of the code the entry is for.
type Sought struct {
	Issue  report.Issue
	Module string
	Entry  baseline.Entry
	Count  int
}

// Origin says where the history has a finding: Commit is the last commit that had it, and
// Until the next one.
type Origin struct{ Commit, Until string }

// state is what two files were before a commit, by names that git knows their text by.
type state struct{ source, record string }

// BroughtBack looks for findings that the code before the change had and lost again: a
// state of the branch at ref in which the file had the declaration as it is now, and the
// baseline as many findings for it. It goes by first parents, since a commit inside a
// merged pull request can have what the branch never had. The result is not whole when the
// clone lacks a part of the history.
func (r *Repo) BroughtBack(ref Reference, edits *Edits, sought []Sought) (found map[report.Issue]*Origin, whole bool) {
	type files struct{ source, record string }
	of := make([]files, len(sought))
	var paths []string
	sought = slices.Clone(sought)
	for i, s := range sought {
		s.Entry.Rule = edits.Renames[s.Module].Old(s.Entry.Dir, s.Entry.Rule)
		sought[i] = s
		source, ok := r.Rel(s.Issue.Written().Filename)
		// By the module, since the directory of the record can be gone.
		module, in := r.Rel(s.Module)
		record := r.spelled(path.Join(module, filepath.ToSlash(baseline.Path("")), s.Entry.Rule+".yaml"))
		if ok && in && !strings.Contains(source+record, "\n") {
			of[i] = files{source, record}
			paths = append(paths, source, record)
		}
	}
	touches, err := r.touches(ref, paths)
	if err != nil {
		return nil, false
	}
	blobs, err := r.blobs()
	if err != nil {
		return nil, false
	}
	defer blobs.close()
	found = map[report.Issue]*Origin{}
	counts := map[string]baseline.Counts{} // by the record, its text and the module
	for i, s := range sought {
		f := of[i]
		if f.source == "" {
			continue
		}
		// Until a commit touches one, it is as at ref.
		at := state{ref.Commit + ":" + f.source, ref.Commit + ":" + f.record}
		had := map[string]bool{} // the declaration, by the text of the file
		for _, t := range touches {
			source, record := t.before[f.source], t.before[f.record]
			if source == "" && record == "" {
				continue
			}
			if source != "" {
				at.source = source
			}
			if record != "" {
				at.record = record
			}
			key := s.Module + "\x00" + f.record + "\x00" + at.record
			allowed, ok := counts[key]
			if !ok {
				allowed = recordIn(s.Module, s.Entry.Rule, blobs.text(at.record))
				counts[key] = allowed
			}
			if allowed[s.Entry] < s.Count {
				continue
			}
			same, ok := had[at.source]
			if !ok {
				same = edits.asIn(f.source, s.Issue.Written(), blobs.text(at.source))
				had[at.source] = same
			}
			if same {
				found[s.Issue] = &Origin{t.parent, t.commit}
				break
			}
		}
	}
	return found, !blobs.missing && r.ask("rev-parse", "--is-shallow-repository") == "false"
}

// recordIn returns the numbers in the file of a rule, none when it cannot be read.
func recordIn(module, rule string, text []byte) baseline.Counts {
	record, err := baseline.At(module, map[string][]byte{rule + ".yaml": text})
	if err != nil {
		return nil
	}
	return record.Violations
}

// asIn reports whether an older text of a file has the declaration or import at a place in
// the present one as it is now. Outside of both, all of the file counts.
func (e *Edits) asIn(name string, at token.Position, older []byte) bool {
	older = lines(e.comparable(name, older))
	u, ok := e.unitAt(name, at)
	if !ok {
		now, err := os.ReadFile(e.repo.path(name))
		return err == nil && len(older) > 0 && bytes.Equal(lines(now), older)
	}
	// Most of a long history has another text, and needs no parsing to tell.
	if slices.ContainsFunc(u.lines, func(line string) bool { return !bytes.Contains(older, []byte(line)) }) {
		return false
	}
	return slices.ContainsFunc(unitsOf(name, name, older), func(was *unit) bool {
		return was.at == u.at && was.imported == u.imported && slices.Equal(was.lines, u.lines)
	})
}

// touch is a commit that changed some of the files, with what each was before, and its
// first parent.
type touch struct {
	commit, parent string
	before         map[string]string
}

// noFetch keeps git from fetching what a partial clone lacks, one object at a time.
var noFetch = []string{"GIT_NO_LAZY_FETCH=1"}

// touches returns the commits that changed one of the files on the way from ref along the
// first parents, from the last one.
func (r *Repo) touches(ref Reference, files []string) ([]touch, error) {
	var in strings.Builder
	in.WriteString(ref.Commit + "\n--\n")
	slices.Sort(files)
	for _, f := range slices.Compact(files) {
		in.WriteString(":(top,literal)" + f + "\n")
	}
	out, err := r.git(call{env: noFetch, stdin: strings.NewReader(in.String()), config: []string{"-c", "log.follow=false", "-c", "log.showSignature=false"}},
		"log", "--stdin", "-z", "--first-parent", "-m", "--raw", "--no-abbrev", "--no-renames", "--format=%H %P")
	if err != nil {
		return nil, err
	}
	// "<commit> <parents>\0\n:<mode> <mode> <blob> <blob> <status>\0<file>\0:..."
	var touches []touch
	tokens := strings.Split(string(out), "\x00")
	for i := 0; i < len(tokens); i++ {
		token := strings.TrimPrefix(tokens[i], "\n")
		fields := strings.Fields(token)
		switch {
		case !strings.HasPrefix(token, ":"):
			if len(fields) < 2 {
				return touches, nil // the first commit, which had nothing before it
			}
			touches = append(touches, touch{fields[0], fields[1], map[string]string{}})
		case len(fields) != 5 || i+1 == len(tokens):
			return nil, fmt.Errorf("git log: unexpected output %q", token)
		default:
			i++
			if n := len(touches); n > 0 {
				touches[n-1].before[tokens[i]] = fields[2]
			}
		}
	}
	return touches, nil
}

// blobs reads texts from git, one at a time.
type blobs struct {
	in      io.WriteCloser
	out     *bufio.Reader
	end     func() error
	missing bool // a text that the clone lacks was asked for
}

func (r *Repo) blobs() (*blobs, error) {
	cmd := r.command(call{env: noFetch}, "cat-file", "--batch")
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &blobs{in: in, out: bufio.NewReader(out), end: cmd.Wait}, nil
}

func (b *blobs) close() {
	_ = b.in.Close()
	_ = b.end()
}

// text returns what git has by a name, or nil.
func (b *blobs) text(name string) []byte {
	if strings.Trim(name, "0") == "" {
		return nil // the file was not there
	}
	if _, err := fmt.Fprintln(b.in, name); err != nil {
		b.missing = true
		return nil
	}
	// "<blob> blob <size>\n<text>\n", or "<name> missing\n"
	header, err := b.out.ReadString('\n')
	var blob, kind string
	var size int
	if n, _ := fmt.Sscan(header, &blob, &kind, &size); err != nil || n != 3 {
		// A name with a colon is of a file that need not be there.
		b.missing = b.missing || err != nil || !strings.Contains(name, ":")
		return nil
	}
	text := make([]byte, size+1)
	if _, err := io.ReadFull(b.out, text); err != nil {
		b.missing = true
		return nil
	}
	return text[:size]
}

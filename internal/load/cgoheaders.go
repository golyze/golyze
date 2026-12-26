package load

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Header is a file that the C compiler read for the preambles of a package, with
// the hash of its content then.
type Header struct{ Path, Hash string }

// SameHeaders reports whether every header still has its content.
func SameHeaders(headers []Header) bool {
	for _, h := range headers {
		if hash, err := hashFile(h.Path); err != nil || hash != h.Hash {
			return false
		}
	}
	return true
}

func hashFile(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// headersFile holds the headers of a stored output of cgo.
const headersFile = "headers"

func writeHeaders(dir string, headers []Header) error {
	b, err := json.Marshal(headers)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, headersFile), b, 0o644)
}

// currentHeaders returns the headers of the output stored in dir, if every one
// still has its content.
func currentHeaders(dir string) ([]Header, bool) {
	var headers []Header
	b, err := os.ReadFile(filepath.Join(dir, headersFile))
	if err != nil || json.Unmarshal(b, &headers) != nil || !SameHeaders(headers) {
		return nil, false
	}
	return headers, true
}

// headerScan is what the preambles of a package read.
type headerScan struct {
	headers []Header
	// goMayBeOlder is set when what go has cached of cgo can be older than a
	// header, whose content is not in go's key: a stored header has changed, or
	// one was read that is not of the toolchain, not a file of the package and
	// not in the module cache.
	goMayBeOlder bool
	ok           bool // false when the headers are unknown
}

// scanHeaders runs the preprocessor over the preambles of p, as the cgo tool
// compiles them. flags must be ones that the go command accepts.
func scanHeaders(ctx context.Context, g *Graph, o Options, p *Package, flags []string) headerScan {
	cc := strings.Fields(g.GoEnv["CC"])
	if len(cc) == 0 {
		return headerScan{}
	}
	// The cgo tool adds -I for the package directory, which <...> needs.
	args := slices.Concat(cc[1:], []string{"-E", "-w", "-xc"}, flags, gccMachine(g), []string{"-I", ".", "-"})
	system := map[string]bool{}
	for _, f := range p.cgo.files {
		src, ok := o.overlay[f]
		if !ok {
			var err error
			if src, err = os.ReadFile(f); err != nil {
				return headerScan{}
			}
		}
		preamble, err := preambleOf(f, src)
		if err != nil {
			return headerScan{}
		}
		cmd := exec.CommandContext(ctx, cc[0], args...)
		cmd.Dir = p.Dir
		cmd.Env = append(slices.Clone(envOrCurrent(o.Env)), "PWD="+p.Dir)
		cmd.Stdin = strings.NewReader(preamble)
		var stdout bytes.Buffer
		cmd.Stdout = &stdout
		if err := runGroup(cmd); err != nil {
			return headerScan{}
		}
		if err := includedFiles(&stdout, system); err != nil {
			return headerScan{}
		}
	}
	scan := headerScan{ok: true}
	for name, isSystem := range system {
		// Not filepath.Join, which would resolve ".." before a symbolic link does.
		path := name
		if !filepath.IsAbs(path) {
			path = p.Dir + string(filepath.Separator) + path
		}
		hash, err := hashFile(path)
		if err != nil {
			return headerScan{}
		}
		scan.headers = append(scan.headers, Header{path, hash})
		// A module in the cache does not change, so neither does a header of one.
		clean := filepath.Clean(path)
		if modcache := g.GoEnv["GOMODCACHE"]; (!isSystem || !ofToolchain(clean)) && !slices.Contains(p.OtherFiles, clean) &&
			(modcache == "" || !strings.HasPrefix(clean, modcache+string(filepath.Separator))) {
			scan.goMayBeOlder = true
		}
	}
	slices.SortFunc(scan.headers, func(a, b Header) int { return strings.Compare(a.Path, b.Path) })
	return scan
}

// ofToolchain reports whether a header of the system is one of the compiler, of
// the C library or of an SDK. The compiler also calls those of -isystem and of
// /usr/local/include headers of the system, which change like any other.
func ofToolchain(path string) bool {
	return slices.ContainsFunc([]string{"/usr/include/", "/usr/lib/", "/usr/lib64/", "/nix/store/", "/Library/Developer/", "/Applications/"}, func(dir string) bool {
		return strings.HasPrefix(path, dir)
	})
}

// gccMachine is what the cgo tool adds to the flags for the target.
func gccMachine(g *Graph) []string {
	darwin := g.GoEnv["GOOS"] == "darwin" || g.GoEnv["GOOS"] == "ios"
	switch g.GoEnv["GOARCH"] {
	case "amd64":
		if darwin {
			return []string{"-arch", "x86_64", "-m64"}
		}
		return []string{"-m64"}
	case "arm64":
		if darwin {
			return []string{"-arch", "arm64"}
		}
	case "386":
		return []string{"-m32"}
	case "arm":
		return []string{"-marm"}
	}
	return nil
}

// preambleOf returns the C code above the import "C" declarations of a file,
// without its #cgo lines.
func preambleOf(name string, src []byte) (string, error) {
	f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.ImportsOnly|parser.ParseComments)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	for _, d := range f.Decls {
		decl, ok := d.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, s := range decl.Specs {
			spec, ok := s.(*ast.ImportSpec)
			if !ok || spec.Path.Value != `"C"` {
				continue
			}
			doc := spec.Doc
			if doc == nil && len(decl.Specs) == 1 {
				doc = decl.Doc
			}
			if doc == nil {
				continue
			}
			for _, c := range doc.List {
				text := c.Text[2:]
				if c.Text[1] == '*' {
					text = c.Text[2 : len(c.Text)-2]
				}
				for line := range strings.SplitSeq(text, "\n") {
					if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "#cgo"); ok && (rest == "" || rest[0] == ' ' || rest[0] == '\t') {
						line = ""
					}
					out.WriteString(line + "\n")
				}
			}
		}
	}
	return out.String(), nil
}

// includedFiles adds the files that the line markers of preprocessed C enter,
// and whether each is a header of the system.
func includedFiles(r io.Reader, system map[string]bool) error {
	br := bufio.NewReader(r)
	for {
		line, err := br.ReadString('\n')
		if name, flags, ok := lineMarker(line); ok && slices.Contains(flags, "1") && !strings.HasPrefix(name, "<") {
			system[name] = slices.Contains(flags, "3")
		}
		if errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
	}
}

// lineMarker reads `# 12 "file" 1 3`.
func lineMarker(line string) (name string, flags []string, ok bool) {
	rest, ok := strings.CutPrefix(line, "# ")
	if !ok {
		return "", nil, false
	}
	open, end := strings.IndexByte(rest, '"'), strings.LastIndexByte(rest, '"')
	if open < 0 || end <= open {
		return "", nil, false
	}
	name, err := strconv.Unquote(rest[open : end+1])
	return name, strings.Fields(rest[end+1:]), err == nil
}

// storesGoList reports whether files that go list gave can be stored with the
// headers: go's cache can be older than a header.
func (s headerScan) storesGoList() bool { return s.ok && !s.goMayBeOlder }

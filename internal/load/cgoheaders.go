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
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/tempdir"
)

// Header is a file that the C compiler read for the preambles of a package, with
// the hash of its content then.
type Header struct {
	Path, Hash  string
	Size, MTime int64
	// Recent is set when another change could leave the size and time: the
	// file had just changed as it was hashed, or has the time that the Nix
	// store gives to every file.
	Recent bool
}

// recent is longer than the coarsest modification time of a file system.
const recent = 2 * time.Second

// SameHeaders reports whether every header still has its content. It reads a
// file only when its size and time do not tell: a run without changes checks
// hundreds of headers, some of them large.
func SameHeaders(headers []Header) bool {
	for _, h := range headers {
		fi, err := os.Stat(h.Path)
		if err != nil || fi.Size() != h.Size {
			return false
		}
		if !h.Recent && fi.ModTime().UnixNano() == h.MTime {
			continue
		}
		if now, err := readHeader(h.Path); err != nil || now.Hash != h.Hash {
			return false
		}
	}
	return true
}

func readHeader(path string) (Header, error) {
	read := time.Now()
	fi, err := os.Stat(path)
	if err != nil {
		return Header{}, err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return Header{}, err
	}
	sum := sha256.Sum256(b)
	return Header{Path: path, Hash: hex.EncodeToString(sum[:]), Size: int64(len(b)), MTime: fi.ModTime().UnixNano(), Recent: read.Sub(fi.ModTime()) < recent || fi.ModTime().Unix() <= 1}, nil
}

// headersFile holds the headers of a stored output of cgo, sealed together with
// the Go files of the output.
const headersFile = "headers"

// writeHeaders completes the output in dir, which has its Go files by then.
func writeHeaders(dir string, headers []Header) error {
	b, err := json.Marshal(headers)
	if err != nil {
		return err
	}
	files, err := outputFiles(dir)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, headersFile), cache.Seal(b, files...), 0o644)
}

// storedHeaders returns the headers of the output stored in dir. It reports false
// when they or a Go file of the output are damaged or gone.
func storedHeaders(dir string) ([]Header, bool) {
	sealed, err := os.ReadFile(filepath.Join(dir, headersFile))
	if err != nil {
		return nil, false
	}
	files, err := outputFiles(dir)
	if err != nil {
		return nil, false
	}
	b, ok := cache.Unseal(sealed, files...)
	var headers []Header
	if !ok || json.Unmarshal(b, &headers) != nil {
		return nil, false
	}
	return headers, true
}

// outputFiles reads the Go files of cgo's output in dir, in the order of their names.
func outputFiles(dir string) ([][]byte, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var files [][]byte
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".go" {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		files = append(files, b)
	}
	return files, nil
}

// preprocessors bounds the preprocessors that run at once.
var preprocessors = make(chan struct{}, runtime.GOMAXPROCS(0))

// headerScan is what the preambles of a package read.
type headerScan struct {
	headers []Header
	// goMayBeOlder is set when what go has cached of cgo can be older than a
	// header, whose content is not in go's key: a stored header has changed, or
	// one was read that is not of the toolchain, not a file of the package and
	// not in the module cache.
	goMayBeOlder bool
	ok           bool // false when headers are missing or the hash of one is unknown
}

// scanHeaders runs the preprocessor over the preambles of p, as the cgo tool
// compiles them, unless headersFromText can tell what it reads. flags must be ones that the go command accepts, and since a
// time before anything compiles them in this run.
func scanHeaders(ctx context.Context, g *Graph, o Options, p *Package, flags []string, since time.Time) headerScan {
	cc := strings.Fields(g.GoEnv["CC"])
	if len(cc) == 0 {
		return headerScan{}
	}
	args := slices.Concat(cc[1:], []string{"-E", "-w", "-xc"}, flags, gccMachine(g), []string{"-I", "."})
	// Files of a package often include the same headers, and one preprocessor
	// run is enough for them.
	preambles := map[string]string{}
	var all []string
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
		preambles[includeKey(preamble)] = preamble
		all = append(all, preamble)
	}
	if scan, ok := headersFromText(g, o, p, flags, all, since); ok {
		return scan
	}
	// Like the cgo tool, compile a file outside the package directory, and name
	// that directory last. From standard input, the compiler would look for "..."
	// there first, and name another header than the one that cgo reads.
	dir, remove, err := tempdir.MakeIn(o.TempDir, "golyze-headers-")
	if err != nil {
		return headerScan{}
	}
	defer remove()
	system := map[string]bool{}
	var mu sync.Mutex
	var failed error
	n := 0
	var wg sync.WaitGroup
	for _, preamble := range preambles {
		file := filepath.Join(dir, strconv.Itoa(n)+".c")
		n++
		wg.Go(func() {
			preprocessors <- struct{}{}
			defer func() { <-preprocessors }()
			cmd := exec.CommandContext(ctx, cc[0], append(slices.Clone(args), file)...)
			cmd.Dir = p.Dir
			cmd.Env = append(slices.Clone(envOrCurrent(o.Env)), "PWD="+p.Dir)
			var stdout bytes.Buffer
			cmd.Stdout = &stdout
			err := os.WriteFile(file, []byte(preamble), 0o600)
			if err == nil {
				err = runGroup(cmd)
			}
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				err = includedFiles(&stdout, system)
			}
			failed = errors.Join(failed, err)
		})
	}
	wg.Wait()
	if failed != nil {
		return headerScan{}
	}
	scan := headerScan{ok: true}
	for name, isSystem := range system {
		// Not filepath.Join, which would resolve ".." before a symbolic link does.
		path := name
		if !filepath.IsAbs(path) {
			path = p.Dir + string(filepath.Separator) + path
		}
		h, ok := readUnchanged(path, since)
		scan.ok = scan.ok && ok
		scan.headers = append(scan.headers, h)
		// A module in the cache does not change, so neither does a header of one.
		clean := filepath.Clean(path)
		if (!isSystem || !OfToolchain(clean)) && !slices.Contains(p.OtherFiles, clean) && !g.ModCache().Holds(clean) {
			scan.goMayBeOlder = true
		}
	}
	slices.SortFunc(scan.headers, func(a, b Header) int { return strings.Compare(a.Path, b.Path) })
	return scan
}

// readUnchanged is readHeader for a header that did not change during this run:
// the compiler may have read what was there before a change, and its output
// must not be kept with the hash of this.
func readUnchanged(path string, since time.Time) (Header, bool) {
	h, err := readHeader(path)
	h.Path = path
	changed := h.MTime >= since.Add(-recent).UnixNano() && h.MTime <= time.Now().Add(recent).UnixNano()
	return h, err == nil && !changed
}

// OfToolchain reports whether a header of the system is one of the compiler, of
// the C library or of an SDK. The compiler also calls those of -isystem and of
// /usr/local/include headers of the system, which change like any other.
func OfToolchain(path string) bool {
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

// includeKey is the same for preambles that include the same files: their
// directives, which the rest of the C cannot change. A comment or a trigraph
// can hide a line that looks like one, so a preamble with either is its own key.
func includeKey(preamble string) string {
	if strings.Contains(preamble, "/*") || strings.Contains(preamble, "??") || strings.Contains(preamble, "%:") {
		return preamble
	}
	var key strings.Builder
	continued := false
	for line := range strings.Lines(preamble) {
		directive := continued || strings.HasPrefix(strings.TrimSpace(line), "#")
		if directive {
			key.WriteString(line)
		}
		// A backslash also carries a line comment on to the next line.
		continued = strings.HasSuffix(strings.TrimRight(line, " \t\r\n"), "\\")
		if continued && !directive {
			return preamble
		}
	}
	return key.String()
}

// includedFiles adds the files that the line markers of preprocessed C enter,
// and whether each is a header of the system.
func includedFiles(r io.Reader, system map[string]bool) error {
	br := bufio.NewReader(r)
	for {
		line, err := br.ReadString('\n')
		if name, flags, ok := lineMarker(line); ok && slices.Contains(flags, "1") && !strings.HasPrefix(name, "<") {
			// Not a header of the system if any preamble reads it as another.
			before, seen := system[name]
			system[name] = slices.Contains(flags, "3") && (before || !seen)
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

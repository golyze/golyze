package load

import (
	"github.com/golyze/golyze/internal/lazyregexp"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Where a header can be found with no flag or variable that adds a directory,
// beside the directories of the compiler itself.
var localInclude, systemInclude = "/usr/local/include", "/usr/include"

var (
	// A directive can follow a comment on its line.
	directive = lazyregexp.New(`^(?:.*?\*/)?(?:[ \t]|/\*.*?\*/)*#[ \t]*(.*)`)
	included  = lazyregexp.New(`^include[ \t]*(?:"([^"]+)"|<([^>]+)>)`)
)

// headersFromText is what scanHeaders gives, read from the text of the
// preambles and of the headers of the package that they include, for a package
// that can reach no other header than those and the toolchain's: a
// preprocessor run takes longer than the rest of a run that has go's cache.
// ok is false where the text cannot tell.
//
// Of the toolchain's headers it records only those that are named and are in
// systemInclude or its directory of a target, so a change in one that they include is not seen.
func headersFromText(g *Graph, o Options, p *Package, flags []string, preambles []string, since time.Time) (headerScan, bool) {
	if !addsNoInclude(g, o, p, flags) {
		return headerScan{}, false
	}
	type text struct{ dir, content string }
	var queue []text
	for _, preamble := range preambles {
		queue = append(queue, text{p.Dir, preamble})
	}
	// Debian's compilers also search a directory of the target below each of
	// these. They are listed once: there are thousands of entries to look through.
	localTargets, lerr := filepath.Glob(filepath.Join(localInclude, "*-linux-*"))
	systemTargets, serr := filepath.Glob(filepath.Join(systemInclude, "*-linux-*"))
	if lerr != nil || serr != nil {
		return headerScan{}, false
	}
	localDirs, systemDirs := append(localTargets, localInclude), append(systemTargets, systemInclude)
	read, system, seen := map[string]bool{}, map[string]bool{}, map[text]bool{}
	for len(queue) > 0 {
		t := queue[0]
		queue = queue[1:]
		content := strings.ReplaceAll(t.content, "\r\n", "\n")
		if spelledOtherwise(content) {
			return headerScan{}, false
		}
		content = strings.ReplaceAll(content, "\\\n", "")
		for line := range strings.Lines(content) {
			// The regular expression takes too long for every line of a large header.
			if start := strings.TrimLeft(line, " \t"); !strings.HasPrefix(start, "#") && (!strings.Contains(line, "#") || !strings.Contains(line, "/")) {
				continue
			}
			m := directive.Get().FindStringSubmatch(line)
			if m == nil {
				continue
			}
			rest := m[1]
			if strings.HasPrefix(rest, "/*") {
				return headerScan{}, false
			}
			if !strings.HasPrefix(rest, "include") && !strings.HasPrefix(rest, "import") && !strings.HasPrefix(rest, "embed") {
				continue
			}
			name := included.Get().FindStringSubmatch(rest)
			if name == nil {
				return headerScan{}, false // a macro, #include_next or the like
			}
			quoted, angled := name[1], name[2]
			file := quoted + angled
			if filepath.IsAbs(file) || slices.Contains(strings.Split(file, "/"), "..") {
				return headerScan{}, false
			}
			// Headers name the same ones over and over.
			from := p.Dir
			if quoted != "" {
				from = t.dir
			}
			if seen[text{from, file}] {
				continue
			}
			seen[text{from, file}] = true
			dirs := []string{p.Dir}
			if quoted != "" && t.dir != p.Dir {
				dirs = append(dirs, t.dir)
			}
			for _, dir := range dirs {
				path := filepath.Join(dir, file)
				if _, err := os.Stat(path); err != nil || read[path] {
					continue
				}
				// Only the files that are in the key of cgo's output.
				if !slices.Contains(p.OtherFiles, path) {
					return headerScan{}, false
				}
				if _, ok := readUnchanged(path, since); !ok {
					return headerScan{}, true
				}
				b, err := os.ReadFile(path)
				if err != nil {
					return headerScan{}, false
				}
				read[path] = true
				queue = append(queue, text{filepath.Dir(path), string(b)})
			}
			for _, dir := range localDirs {
				if _, err := os.Stat(filepath.Join(dir, file)); err == nil {
					return headerScan{}, false
				}
			}
			for _, dir := range systemDirs {
				system[filepath.Join(dir, file)] = true
			}
		}
	}
	scan := headerScan{ok: true}
	for path := range system {
		if _, err := os.Stat(path); err != nil {
			continue
		}
		h, ok := readUnchanged(path, since)
		scan.ok = scan.ok && ok
		scan.headers = append(scan.headers, h)
	}
	slices.SortFunc(scan.headers, func(a, b Header) int { return strings.Compare(a.Path, b.Path) })
	return scan, true
}

// spelledOtherwise reports whether content may spell a directive or end a
// line in a way that directive does not know: with digraphs, trigraphs, a byte
// order mark, the other white space of C, or space behind the backslash of a
// line that goes on. It searches for each, which a regular expression of all of
// them does far slower.
func spelledOtherwise(content string) bool {
	for _, s := range []string{"%:", "??=", "\uFEFF", "\f", "\v", "\r"} {
		if strings.Contains(content, s) {
			return true
		}
	}
	if !strings.Contains(content, " \n") && !strings.Contains(content, "\t\n") {
		return false
	}
	for line := range strings.Lines(content) {
		text := strings.TrimSuffix(line, "\n")
		if rest := strings.TrimRight(text, " \t"); rest != text && strings.HasSuffix(rest, `\`) {
			return true
		}
	}
	return false
}

// CompilerEnv returns the entries of env, or of the current environment when it is nil,
// with which the C compiler finds other headers or takes more flags. Those of the go
// command are in Graph.GoEnv.
func CompilerEnv(env []string) []string {
	var out []string
	for _, kv := range envOrCurrent(env) {
		name, value, _ := strings.Cut(kv, "=")
		// The last two are of Nix's wrapper of the compiler and of clang.
		if value != "" && (name == "CPATH" || name == "C_INCLUDE_PATH" || strings.HasPrefix(name, "NIX_CFLAGS_COMPILE") || name == "CCC_OVERRIDE_OPTIONS") {
			out = append(out, kv)
		}
	}
	slices.Sort(out)
	return out
}

// addsNoInclude reports whether the compiler searches the package directory and
// its own directories alone. It knows the flags that add none, not those that do.
func addsNoInclude(g *Graph, o Options, p *Package, flags []string) bool {
	switch g.GoEnv["CC"] {
	case "cc", "gcc", "clang":
	default:
		return false // another command can pass more flags on
	}
	if len(CompilerEnv(o.Env)) > 0 {
		return false
	}
	dir, err := os.Stat(p.Dir)
	if err != nil {
		return false
	}
	for _, flag := range flags {
		if include, ok := strings.CutPrefix(flag, "-I"); ok {
			if fi, err := os.Stat(include); err != nil || !filepath.IsAbs(include) || !os.SameFile(dir, fi) {
				return false
			}
			continue
		}
		if !slices.ContainsFunc([]string{"-D", "-U", "-std=", "-O", "-g", "-W", "-pthread", "-fPIC", "-fpic", "-m"}, func(prefix string) bool {
			return strings.HasPrefix(flag, prefix)
		}) || strings.HasPrefix(flag, "-Wp,") || flag == "-D" || flag == "-U" {
			return false
		}
	}
	return true
}

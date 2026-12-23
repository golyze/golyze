package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
	"golang.org/x/mod/zip"

	"github.com/golyze/golyze/internal/scheduled"
)

// proxy serves modules to the go command, by path, version and file. A path
// with no version cannot be reached.
type proxy map[string]map[string]map[string]string

type memoryFile struct{ name, content string }

func (f memoryFile) Path() string                { return f.name }
func (f memoryFile) Lstat() (os.FileInfo, error) { return memoryInfo{f}, nil }
func (f memoryFile) Open() (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader(f.content)), nil
}

type memoryInfo struct{ f memoryFile }

func (i memoryInfo) Name() string       { return filepath.Base(i.f.name) }
func (i memoryInfo) Size() int64        { return int64(len(i.f.content)) }
func (i memoryInfo) Mode() os.FileMode  { return 0o644 }
func (i memoryInfo) ModTime() time.Time { return time.Time{} }
func (i memoryInfo) IsDir() bool        { return false }
func (i memoryInfo) Sys() any           { return nil }

func (p proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path, query, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/@")
	versions, ok := p[path]
	if !ok {
		http.NotFound(w, r)
		return
	}
	if len(versions) == 0 {
		http.Error(w, "the server is down", http.StatusBadGateway)
		return
	}
	sorted := slices.SortedFunc(maps.Keys(versions), semver.Compare)
	info := func(v string) {
		fmt.Fprintf(w, `{"Version": %q, "Time": "2026-12-22T04:32:38Z", "Origin": {"VCS": "git", "URL": "https://github.com/o/r", "Ref": "refs/tags/%s"}}`, v, v)
	}
	query, _ = strings.CutPrefix(query, "v/")
	v := strings.TrimSuffix(query, filepath.Ext(query))
	switch {
	case query == "latest":
		info(sorted[len(sorted)-1])
	case query == "list":
		for _, v := range sorted {
			if !module.IsPseudoVersion(v) {
				fmt.Fprintln(w, v)
			}
		}
	case strings.HasSuffix(query, ".info"):
		info(v)
	case strings.HasSuffix(query, ".mod"):
		fmt.Fprintf(w, "module %s\n", path)
	case strings.HasSuffix(query, ".zip"):
		files := []zip.File{memoryFile{"go.mod", "module " + path + "\n"}}
		for name, content := range versions[v] {
			files = append(files, memoryFile{name, content})
		}
		if err := zip.Create(w, module.Version{Path: path, Version: v}, files); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	}
}

// useProxy makes the go command take modules from p alone.
func useProxy(t *testing.T, p proxy) {
	server := httptest.NewServer(p)
	t.Cleanup(server.Close)
	cache := t.TempDir()
	t.Setenv("GOPROXY", server.URL)
	t.Setenv("GOSUMDB", "off")
	t.Setenv("GOMODCACHE", cache)
	t.Cleanup(func() { // its files are read-only
		cmd := exec.Command("go", "clean", "-modcache")
		cmd.Dir = os.TempDir()
		cmd.Env = append(os.Environ(), "GOMODCACHE="+cache)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("go clean -modcache: %v: %s", err, out)
		}
	})
	wait := retryWait
	retryWait = 0
	t.Cleanup(func() { retryWait = wait })
}

func TestCopyCheck(t *testing.T) {
	const up = "example.com/up"
	const analyzer = "package up\n\nimport \"golang.org/x/tools/go/analysis\"\n\n"
	rule := func(names ...string) string {
		s := analyzer
		for _, n := range names {
			s += fmt.Sprintf("var %s = &analysis.Analyzer{Name: %q}\n", strings.ToUpper(n), n)
		}
		return s
	}
	v1 := map[string]string{"rule.go": rule("one"), "same.go": "package up\n", "sub/part.go": "package sub\n", "cmd/main.go": "package main\n"}
	with := func(files map[string]string) map[string]string {
		out := maps.Clone(v1)
		for name, content := range files {
			if content == "" {
				delete(out, name)
			} else {
				out[name] = content
			}
		}
		return out
	}
	const vuln = `{"vulns": [
		{"id": "GHSA-1", "aliases": ["CVE-1", "GO-1"], "summary": "Hangs for @someone.", "affected": [{"package": {"name": "example.com/up"}, "ranges": [{"events": [{"introduced": "0"}, {"fixed": "1.2.0"}]}]}]},
		{"id": "GO-1", "aliases": ["CVE-1", "GHSA-1"], "summary": "Hangs."},
		{"id": "GO-2", "withdrawn": "2026-01-01T00:00:00Z"}]}`

	extractor, err := NewExtractor(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name     string
		releases map[string]map[string]string
		paths    proxy // more modules
		edit     func(c *Copy)
		options  Options
		imported string
		untagged bool
		osv      string // the answer; "down" is an error

		title     string // of the issue, or ""
		body      []string
		notInBody []string
		compared  string // from and to
		kept      bool
		failed    string
	}{
		{name: "no newer release"},
		{
			name:     "a release that touches nothing copied",
			releases: map[string]map[string]string{"v1.1.0": with(map[string]string{"cmd/main.go": "package main // new\n", "sub/other.go": "package sub\n"})},
		},
		{
			name:     "a changed file",
			releases: map[string]map[string]string{"v1.1.0": with(map[string]string{"same.go": "package up // new\n", "new.go": "package up\n", "sub/part.go": ""})},
			title:    "Update the copy of up to 1.1.0",
			body: []string{
				"- `internal/third_party/up` is a copy of `example.com/up` `v1.0.0`.",
				"`example.com/up v1.1.0`, from 2026-12-22. [Everything that changed upstream](https://github.com/o/r/compare/v1.0.0...v1.1.0)",
				"golyze changed these too, and its change has to be made again:\n\n- `sub/part.go` (removed), in `internal/third_party/up/part.go`: Half of it.\n",
				"The others are as they are upstream:\n\n- `same.go`\n",
				"## New files next to copied ones\n\n- `new.go`\n",
				"version: v1.1.0\n    reason:",
			},
			notInBody: []string{"## Rules and options", "## Known vulnerabilities", "Renovate"},
			compared:  "v1.0.0 v1.1.0",
		},
		{
			name:     "a new rule in a file that is not copied",
			releases: map[string]map[string]string{"v1.1.0": with(map[string]string{"cmd/main.go": rule("two")})},
			title:    "Update the copy of up to 1.1.0",
			body:     []string{"- New: `rule two`, in `cmd/main.go`\n"},
			compared: "v1.0.0 v1.1.0",
		},
		{
			name:     "a new rule that a record with a star stands for",
			releases: map[string]map[string]string{"v1.1.0": with(map[string]string{"cmd/main.go": rule("two")})},
			options:  Options{NotOffered: []Decision{{Reason: "x", Items: []Item{"rule t*"}}}},
			title:    "Update the copy of up to 1.1.0",
			body:     []string{"golyze needs no change: `internal/upstream/options.yaml` has `rule t*`"},
			compared: "v1.0.0 v1.1.0",
		},
		{
			name:     "a new rule that golyze already imports",
			releases: map[string]map[string]string{"v1.1.0": with(map[string]string{"cmd/main.go": rule("two")})},
			imported: "v1.1.0",
		},
		{
			name:     "a copied file changed in the version that golyze already imports",
			releases: map[string]map[string]string{"v1.1.0": with(map[string]string{"same.go": "package up // new\n"})},
			imported: "v1.1.0",
			title:    "Update the copy of up to 1.1.0",
			body:     []string{"imports the module itself, at `v1.1.0`. Renovate updates that import separately, in a pull request that does not touch the copy: the copy stays at `v1.0.0` until"},
			compared: "v1.0.0 v1.1.0",
		},
		{
			name:     "a reviewed release",
			releases: map[string]map[string]string{"v1.1.0": with(map[string]string{"same.go": "package up // new\n"})},
			edit:     func(c *Copy) { c.Reviewed = &Reviewed{Version: "v1.1.0", Reason: "Only a comment."} },
		},
		{
			name: "a release after the reviewed one",
			releases: map[string]map[string]string{
				"v1.1.0": with(map[string]string{"same.go": "package up // new\n"}),
				"v1.2.0": with(map[string]string{"same.go": "package up // new\n", "rule.go": rule("one", "two")}),
			},
			edit:      func(c *Copy) { c.Reviewed = &Reviewed{Version: "v1.1.0", Reason: "Only a comment."} },
			title:     "Update the copy of up to 1.2.0",
			body:      []string{"says `internal/upstream/copies.yaml`: Only a comment.", "Between `v1.1.0` and `v1.2.0`, 1 changed.", "- `rule.go`\n"},
			notInBody: []string{"- `same.go`"},
			compared:  "v1.0.0 v1.2.0",
		},
		{
			name:     "a new major version",
			paths:    proxy{up + "/v2": {"v2.0.0": with(map[string]string{"same.go": "package up // new\n"})}},
			title:    "Update the copy of up to 2.0.0",
			body:     []string{"`example.com/up/v2 v2.0.0`", "the new major version is another module"},
			compared: "",
		},
		{
			name:  "a new major version after a skipped one",
			paths: proxy{up + "/v3": {"v3.0.0": with(map[string]string{"same.go": "package up // new\n"})}},
			title: "Update the copy of up to 3.0.0",
		},
		{
			name:     "a new major version that only has a prerelease or a commit",
			releases: map[string]map[string]string{"v1.1.0": with(map[string]string{"same.go": "package up // new\n"})},
			paths:    proxy{up + "/v2": {"v2.0.0-alpha.1": v1}, up + "/v3": {"v3.0.0-20261201000000-bbbbbbbbbbbb": v1}},
			title:    "Update the copy of up to 1.1.0",
			compared: "v1.0.0 v1.1.0",
		},
		{
			name:     "a new major version that changes only the paths of its imports",
			releases: map[string]map[string]string{"v1.0.0": with(map[string]string{"same.go": "package up\n\nimport _ \"example.com/up/sub\"\n"})},
			paths:    proxy{up + "/v2": {"v2.0.0": with(map[string]string{"same.go": "package up\n\nimport _ \"example.com/up/v2/sub\"\n"})}},
		},
		{
			name: "a copied file that is back after a reviewed release without it",
			releases: map[string]map[string]string{
				"v1.1.0": with(map[string]string{"sub/part.go": ""}),
				"v1.2.0": v1,
			},
			edit:     func(c *Copy) { c.Reviewed = &Reviewed{Version: "v1.1.0", Reason: "Not needed."} },
			title:    "Update the copy of up to 1.2.0",
			body:     []string{"- `sub/part.go`, in"},
			compared: "v1.0.0 v1.2.0",
		},
		{
			name: "a release after a reviewed major version",
			paths: proxy{up + "/v2": {
				"v2.0.0": with(map[string]string{"same.go": "package up // new\n"}),
				"v2.1.0": with(map[string]string{"same.go": "package up // new\n", "rule.go": rule("one", "two")}),
			}},
			edit:      func(c *Copy) { c.Reviewed = &Reviewed{Version: "v2.0.0", Reason: "Only a comment."} },
			title:     "Update the copy of up to 2.1.0",
			body:      []string{"Between `v2.0.0` and `v2.1.0`, 1 changed.", "- `rule.go`\n", "- New: `rule two`"},
			notInBody: []string{"- `same.go`"},
		},
		{
			name:   "an upstream that cannot be reached",
			paths:  proxy{up: {}},
			failed: "502 Bad Gateway",
		},
		{
			name:     "a vulnerability",
			releases: map[string]map[string]string{"v1.2.0": v1},
			osv:      vuln,
			title:    "Known vulnerability in the copy of up: GO-1",
			body:     []string{"[GO-1](https://osv.dev/vulnerability/GO-1) (`CVE-1, GHSA-1`), fixed in `v1.2.0`: `Hangs.`", "vulnerabilities:\n  GO-1: <why"},
		},
		{
			name:  "a vulnerability of a copy whose upstream was reviewed",
			osv:   vuln,
			edit:  func(c *Copy) { c.Reviewed = &Reviewed{Version: "v1.2.0", Reason: "x"} },
			title: "Known vulnerability in the copy of up: GO-1",
		},
		{
			name: "a vulnerability that a record explains",
			osv:  vuln,
			edit: func(c *Copy) { c.Vulnerabilities = map[string]string{"CVE-1": "golyze never calls it."} },
		},
		{name: "no answer about vulnerabilities", osv: "down", failed: "known vulnerabilities: asking OSV: 503"},
		{name: "an ID that is Markdown", osv: `{"vulns": [{"id": "X\n@someone"}]}`, failed: "which is none"},
		{
			name:     "a change, and no answer about vulnerabilities",
			releases: map[string]map[string]string{"v1.1.0": with(map[string]string{"same.go": "package up // new\n"})},
			osv:      "down",
			title:    "Update the copy of up to 1.1.0",
			body:     []string{"**A part of the check failed**"},
			compared: "v1.0.0 v1.1.0",
			failed:   "known vulnerabilities",
		},
		{
			name: "a vulnerability, and no answer about the latest version",
			osv:  vuln, paths: proxy{up: {}},
			title:  "Known vulnerability in the copy of up: GO-1",
			failed: "latest version",
		},
		{
			name:  "an upstream without releases on another day",
			paths: proxy{up: {"v0.0.0-20260101000000-aaaaaaaaaaaa": v1, "v0.0.0-20261201000000-bbbbbbbbbbbb": with(map[string]string{"same.go": "package up // new\n"})}},
			edit:  func(c *Copy) { c.Version = "v0.0.0-20260101000000-aaaaaaaaaaaa" },
			kept:  true,
		},
		{
			name:     "an upstream without releases",
			paths:    proxy{up: {"v0.0.0-20260101000000-aaaaaaaaaaaa": v1, "v0.0.0-20261201000000-bbbbbbbbbbbb": with(map[string]string{"same.go": "package up // new\n"})}},
			edit:     func(c *Copy) { c.Version = "v0.0.0-20260101000000-aaaaaaaaaaaa" },
			untagged: true,
			title:    "Update the copy of up to commit bbbbbbbbbbbb",
			body:     []string{"The latest commit is"},
			compared: "v0.0.0-20260101000000-aaaaaaaaaaaa v0.0.0-20261201000000-bbbbbbbbbbbb",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// Another upstream is always there, and always behind.
			modules := proxy{
				up:                  {"v1.0.0": v1},
				"example.com/other": {"v1.0.0": v1, "v1.1.0": with(map[string]string{"same.go": "package up // new\n"})},
			}
			maps.Copy(modules[up], tt.releases)
			maps.Copy(modules, tt.paths)
			useProxy(t, modules)
			osv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				switch {
				case !bytes.Contains(body, []byte(`"`+up+`"`)) || tt.osv == "":
					fmt.Fprint(w, "{}")
				case tt.osv == "down":
					http.Error(w, "", http.StatusServiceUnavailable)
				default:
					fmt.Fprint(w, tt.osv)
				}
			}))
			defer osv.Close()

			repo := t.TempDir()
			writeFiles(t, filepath.Join(repo, CopiesDir), map[string]string{
				"up/rule.go": rule("one"), "up/same.go": "package up\n", "up/part.go": "package up // half\n", "up/NOTES.md": "notes",
				"other/same.go": "package up\n",
			})
			c := Copy{
				Module: Module{Module: up, Version: "v1.0.0"},
				Files:  map[string]File{"part.go": {From: []string{"sub/part.go"}, Change: "Half of it."}},
				Own:    map[string]string{"NOTES.md": "About the copy."},
			}
			if tt.edit != nil {
				tt.edit(&c)
			}
			records := &Records{
				Linters: map[string]Linter{"alpha": {Modules: []string{up}}},
				Options: map[string]Options{up: tt.options},
				Copies:  map[string]Copy{"up": c, "other": {Module: Module{Module: "example.com/other", Version: "v1.0.0"}}},
			}
			imported := map[string]string{}
			if tt.imported != "" {
				imported[up] = tt.imported
			}
			report, comparisons := CopyCheck{Root: repo, Records: records, OSV: OSV{URL: osv.URL}, Untagged: tt.untagged}.
				report(extractor, codeFacts{imported: imported, code: Code{Linters: map[string]LinterCode{"alpha": {Modules: []string{up, "example.com/other"}}}}})
			if err := report.Write(filepath.Join(t.TempDir(), "report.json")); err != nil {
				t.Fatal(err)
			}

			var issue scheduled.Issue
			other := false
			for _, i := range report.Issues {
				if i.Key == up {
					issue = i
				}
				other = other || i.Title == "Update the copy of other to 1.1.0"
			}
			if !other {
				t.Error("the other upstream has no issue")
			}
			if issue.Title != tt.title {
				t.Fatalf("got the title %q, want %q; failed: %v", issue.Title, tt.title, report.Failed)
			}
			for _, text := range tt.body {
				if !strings.Contains(issue.Body, text) {
					t.Errorf("the issue lacks %q:\n%s", text, issue.Body)
				}
			}
			for _, text := range tt.notInBody {
				if strings.Contains(issue.Body, text) {
					t.Errorf("the issue has %q:\n%s", text, issue.Body)
				}
			}
			compared := ""
			for _, c := range comparisons {
				if c.Module == up {
					compared = c.From + " " + c.To
					if c.ID != issue.Findings || !slices.Equal(c.Linters, []string{"alpha"}) || !strings.Contains(issue.Body, scheduled.FindingsMark) {
						t.Errorf("the comparison is %+v, and the issue names %q", c, issue.Findings)
					}
				}
			}
			if compared != tt.compared {
				t.Errorf("compares the findings of %q, want %q", compared, tt.compared)
			}
			if kept := slices.Equal(report.Keep, []string{up}); kept != tt.kept {
				t.Errorf("keeps %q, want %v", report.Keep, tt.kept)
			}
			failed := ""
			for _, f := range report.Failed {
				failed += f.Key + ": " + f.Error
			}
			if (failed == "") != (tt.failed == "") || !strings.Contains(failed, tt.failed) {
				t.Errorf("failed: %q, want %q", failed, tt.failed)
			}
		})
	}
}

// The findings of a copy without a linter cannot be compared.
func TestEveryCopyHasLinters(t *testing.T) {
	records, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	code, err := ReadCode(root, records.Copies)
	if err != nil {
		t.Fatal(err)
	}
	importers, err := moduleImporters(root)
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range records.Copies {
		if len(records.lintersOf(codeFacts{code: code, importers: importers}, c.Module.Module)) == 0 {
			t.Errorf("%s: found no linter that is built from it", name)
		}
	}
}

func TestDiffItems(t *testing.T) {
	set := func(items ...Item) map[Item]string {
		out := map[Item]string{}
		for _, i := range items {
			out[i] = "x.go"
		}
		return out
	}
	added, removed := diffItems(set("flag max", "rule a", "key a.b"), set("flag alpha.max", "flag alpha.min", "rule b", "key a.b"))
	if !slices.Equal(added, []Item{"flag alpha.min", "rule b"}) || !slices.Equal(removed, []Item{"rule a"}) {
		t.Errorf("added %q, removed %q", added, removed)
	}
	added, removed = diffItems(set("flag max"), set("flag alpha.max", "flag beta.max"))
	if !slices.Equal(added, []Item{"flag alpha.max", "flag beta.max"}) || !slices.Equal(removed, []Item{"flag max"}) {
		t.Errorf("a second analyzer with the flag: added %q, removed %q", added, removed)
	}
	// An order that varies would rewrite the issue on every run.
	for range 20 {
		added, removed = diffItems(set("flag alpha.max", "flag beta.max"), set("flag max"))
		if len(added) > 0 || !slices.Equal(removed, []Item{"flag beta.max"}) {
			t.Fatalf("one analyzer with the flag left: added %q, removed %q", added, removed)
		}
	}
}

func TestServersThatNeverAnswer(t *testing.T) {
	stop := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		<-stop
	}))
	defer server.Close()
	defer close(stop)
	t.Setenv("GOPROXY", server.URL)
	t.Setenv("GOMODCACHE", t.TempDir())
	for name, ask := range map[string]func(context.Context) error{
		"module proxy": func(ctx context.Context) error { _, err := Latest(ctx, "example.com/up"); return err },
		"OSV": func(ctx context.Context) error {
			_, err := OSV{URL: server.URL}.Vulnerabilities(ctx, Module{Module: "example.com/up", Version: "v1.0.0"})
			return err
		},
	} {
		ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
		start := time.Now()
		if err := ask(ctx); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > retryWait {
			t.Errorf("%s: got %v after %v", name, err, time.Since(start))
		}
		cancel()
	}
}

func TestVulnerabilitiesReadsEveryPage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var query struct {
			Version string
			Token   string `json:"page_token"`
		}
		if err := json.NewDecoder(r.Body).Decode(&query); err != nil || query.Version != "1.0.0" {
			t.Errorf("asked for %+v, %v", query, err)
		}
		if query.Token == "" {
			fmt.Fprint(w, `{"vulns": [{"id": "GO-1"}], "next_page_token": "2"}`)
		} else {
			fmt.Fprint(w, `{"vulns": [{"id": "GO-2"}]}`)
		}
	}))
	defer server.Close()
	got, err := OSV{URL: server.URL}.Vulnerabilities(t.Context(), Module{Module: "example.com/up", Version: "v1.0.0"})
	if err != nil || len(got) != 2 || got[0].ID != "GO-1" || got[1].ID != "GO-2" {
		t.Errorf("got %+v, %v", got, err)
	}
}

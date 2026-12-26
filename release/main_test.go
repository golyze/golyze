package main

import (
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestNext(t *testing.T) {
	for _, c := range []struct {
		last     version
		messages []string
		want     string
	}{
		{version{}, []string{"feat: a"}, "v0.0.1"},
		{version{0, 0, 3}, []string{"feat!: a", "feat: b", "fix: c"}, "v0.0.4"},
		{version{0, 1, 0}, []string{"feat: a", "fix: b"}, "v0.2.0"},
		{version{0, 1, 0}, []string{"fix(cli): b"}, "v0.1.1"},
		{version{0, 1, 0}, []string{"revert: feat: a"}, "v0.1.1"},
		{version{0, 1, 3}, []string{"perf: b", "fix!: a"}, "v0.2.0"},
		{version{0, 1, 3}, []string{"refactor: a\n\ntext\n\nBREAKING CHANGE: b"}, "v0.2.0"},
		{version{1, 4, 2}, []string{"fix: b"}, ""},
	} {
		var changes []change
		for _, m := range c.messages {
			ch, ok := parse(m)
			if !ok {
				t.Fatalf("%q does not parse", m)
			}
			changes = append(changes, ch)
		}
		got := ""
		if v, err := c.last.next(changes); err == nil {
			got = v.String()
		}
		if got != c.want {
			t.Errorf("%v after %v: got %q, want %q", c.messages, c.last, got, c.want)
		}
	}
}

func TestCheckTitle(t *testing.T) {
	for title, ok := range map[string]bool{
		"feat: add a rule":                         true,
		"fix(worker)!: stop it":                    true,
		"chore(release): v0.0.1":                   true,
		"revert: feat: add a rule":                 true,
		"build(deps): update module a/b to v1.2.3": true,
		"Add a rule":                               false,
		"Feat: add a rule":                         false,
		"feature: add a rule":                      false,
		"feat add a rule":                          false,
		"feat:add a rule":                          false,
		"feat(): add a rule":                       false,
		"feat: ":                                   false,
		`Revert "feat: add a rule"`:                false,
		"":                                         false,
	} {
		if err := checkTitle(title); ok != (err == nil) {
			t.Errorf("%q: %v", title, err)
		}
	}
}

// The command runs with a token that can write to the repository, so it must
// not take in code from other modules.
func TestImports(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	for _, name := range files {
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, i := range f.Imports {
			if path, _ := strconv.Unquote(i.Path.Value); strings.Contains(path, ".") {
				t.Errorf("%s imports %s; use the standard library", name, path)
			}
		}
	}
}

// gh stands in for GitHub: a release is a file in releases named by its tag that
// holds "true" for a draft and that the next listing leaves out, a commit whose CI passed is a file named by its hash,
// and FAIL makes the calls that start with it fail.
const gh = `#!/bin/sh
[ "$1 $2" = "$FAIL" ] && { echo "HTTP 502" >&2; exit 1; }
case "$1 $2" in
"release view") cat "$GH_STATE/releases/$3" 2>/dev/null || { echo "release not found" >&2; exit 1; } ;;
"release create")
	[ "$4 $5" = "--draft --verify-tag" ] || exit 1
	echo true > "$GH_STATE/releases/$3"; echo "$3" > "$GH_STATE/unlisted"; echo "$*" > "$GH_STATE/notes" ;;
"api --paginate")
	cd "$GH_STATE/releases" && grep -lr true . | sed 's|^\./||' | grep -vxF "$(cat ../unlisted 2>/dev/null)" | sort
	rm -f ../unlisted ;;
"api repos/{owner}/{repo}/pulls?state=open&base=main&head={owner}:release/next") cat "$GH_STATE/pr" 2>/dev/null || true ;;
"pr create") echo 1 > "$GH_STATE/pr"; echo "$6" > "$GH_STATE/title"; echo "$8" > "$GH_STATE/body" ;;
"pr edit") echo "$5" > "$GH_STATE/title"; echo "$7" > "$GH_STATE/body" ;;
"pr close") rm "$GH_STATE/pr" "$GH_STATE/title" ;;
"api --method")
	case "$*" in *" event=push "*" branch=main "*) ;; *) echo "takes the CI of a pull request" >&2; exit 1 ;; esac
	for a; do case "$a" in head_sha=*) test -e "$GH_STATE/${a#head_sha=}" && echo true || echo false;; esac; done ;;
*) echo "unexpected: $*" >&2; exit 1 ;;
esac
`

type repo struct {
	t             *testing.T
	state, output string
	files         int
}

func newRepo(t *testing.T) *repo {
	dir := t.TempDir()
	r := &repo{t: t, state: filepath.Join(dir, "state"), output: filepath.Join(dir, "output")}
	bin := filepath.Join(dir, "bin")
	for _, d := range []string{filepath.Join(r.state, "releases"), bin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(gh), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("GH_STATE", r.state)
	t.Setenv("GITHUB_OUTPUT", r.output)
	for _, who := range []string{"AUTHOR", "COMMITTER"} {
		t.Setenv("GIT_"+who+"_NAME", "t")
		t.Setenv("GIT_"+who+"_EMAIL", "t@example.invalid")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	work := filepath.Join(dir, "work")
	r.git("init", "--quiet", "--bare", "--initial-branch=main", filepath.Join(dir, "origin"))
	r.git("init", "--quiet", "--initial-branch=main", work)
	t.Chdir(work)
	r.git("remote", "add", "origin", filepath.Join(dir, "origin"))
	r.write("go.mod", "module m\n\ngo 1.27\n\ntoolchain go1.27.5\n")
	r.git("add", "go.mod")
	r.commitTo("ci: one", workflowDir+"/ci.yaml")
	return r
}

func (r *repo) git(args ...string) string {
	r.t.Helper()
	out, err := exec.Command("git", args...).CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *repo) write(name, text string) {
	r.t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// commitTo commits a change of the named files on main.
func (r *repo) commitTo(message string, names ...string) string {
	r.t.Helper()
	r.files++
	for _, name := range names {
		r.write(name, strconv.Itoa(r.files))
		r.git("add", name)
	}
	r.git("commit", "--quiet", "--message", message)
	return r.git("rev-parse", "HEAD")
}

// commit commits a change that reaches users.
func (r *repo) commit(message string) string {
	r.t.Helper()
	return r.commitTo(message, "internal/a.go")
}

func (r *repo) setVersion(v string) string {
	r.t.Helper()
	r.write(versionFile, v+"\n")
	r.git("add", versionFile)
	r.git("commit", "--quiet", "--message", "chore: set the version")
	return r.git("rev-parse", "HEAD")
}

// merge squashes the release pull request into main.
func (r *repo) merge() string {
	r.t.Helper()
	if err := os.Remove(filepath.Join(r.state, "pr")); err != nil {
		r.t.Fatal(err)
	}
	return r.setVersion(r.git("show", "origin/"+branch+":"+versionFile))
}

// pass makes CI pass on a commit.
func (r *repo) pass(commit string) { r.write(filepath.Join(r.state, commit), "") }

func (r *repo) publish(tag string) { r.write(filepath.Join(r.state, "releases", tag), "false\n") }

func (r *repo) read(name string) string {
	text, _ := os.ReadFile(filepath.Join(r.state, name))
	return strings.TrimSpace(string(text))
}

// run runs the command on main as the workflow would, and returns the tags it
// hands on.
func (r *repo) run() (string, error) {
	r.t.Helper()
	r.write(r.output, "")
	err := run()
	r.git("checkout", "--quiet", "--force", "main")
	out, _ := os.ReadFile(r.output)
	return strings.TrimSpace(strings.TrimPrefix(string(out), "tags=")), err
}

// want runs the command, and expects the tag it hands on and the title of the
// release pull request afterwards.
func (r *repo) want(tag, title string) {
	r.t.Helper()
	got, err := r.run()
	if err != nil {
		r.t.Fatal(err)
	}
	if proposed := r.read("title"); got != tag || proposed != title {
		r.t.Fatalf("got tag %q and pull request %q, want %q and %q", got, proposed, tag, title)
	}
}

func (r *repo) tagged(tag, commit string) {
	r.t.Helper()
	if got := r.git("ls-remote", "origin", "refs/tags/"+tag); !strings.HasPrefix(got, commit) || got == "" && commit != "" {
		r.t.Errorf("%s is at %q, want %s", tag, got, commit)
	}
}

func (r *repo) untagged(tag string) {
	r.t.Helper()
	if got := r.git("ls-remote", "origin", "refs/tags/"+tag); got != "" {
		r.t.Errorf("%s is at %s", tag, got)
	}
}

func TestRelease(t *testing.T) {
	r := newRepo(t)
	r.commit("feat: one")
	r.want("", "chore(release): v0.0.1")
	merged := r.merge()
	r.pass(merged)
	r.want("v0.0.1", "chore(release): v0.0.1")
	r.tagged("v0.0.1", merged)
	r.publish("v0.0.1")
	r.commit("ci: two")
	r.want("", "chore(release): v0.0.1")
	r.commit("feat!: three")
	r.want("", "chore(release): v0.0.2")
	if body := r.read("body"); !strings.Contains(body, "## Breaking changes\n\n- feat!: three") || strings.Contains(body, "one") {
		t.Errorf("body: %s", body)
	}
	r.pass(r.merge())
	r.want("v0.0.2", "chore(release): v0.0.2")
	if notes := r.read("notes"); !strings.Contains(notes, "--notes-start-tag v0.0.1 --notes ## Breaking changes\n\n- feat!: three\n\nBuilt with Go 1.27.5.") {
		t.Errorf("release: %s", notes)
	}
}

func TestFilesThatReachNoUser(t *testing.T) {
	r := newRepo(t)
	r.commitTo("feat(bench): one", "bench/a.go")
	r.commitTo("fix: two", "internal/a_test.go", "internal/testdata/b.go", "internal/upstream/b.go", "testdata/c.go", "docs/d.md")
	r.commitTo("feat!: three", "release/main.go")
	r.want("", "")
	r.commitTo("refactor: four", "internal/a.go")
	r.want("", "")
	r.commitTo("refactor!: five", "internal/a.go")
	r.want("", "chore(release): v0.0.1")
}

// A tag goes on the first commit that passes after the version was merged, and
// no version is proposed before that.
func TestFailedCI(t *testing.T) {
	r := newRepo(t)
	r.pass(r.commit("feat: one"))
	r.want("", "chore(release): v0.0.1")
	r.merge()
	r.want("", "chore(release): v0.0.1")
	r.commit("fix: two")
	r.want("", "chore(release): v0.0.1")
	r.untagged("v0.0.1")
	fixed := r.commit("fix: three")
	r.pass(fixed)
	r.pass(r.commit("fix: four"))
	r.want("v0.0.1", "chore(release): v0.0.2")
	r.tagged("v0.0.1", fixed)
	if body := r.read("body"); !strings.Contains(body, "four") || strings.Contains(body, "three") {
		t.Errorf("body: %s", body)
	}
}

// GitHub refuses the tag on a commit whose workflows main has changed since.
func TestChangedWorkflows(t *testing.T) {
	r := newRepo(t)
	r.commit("feat: one")
	r.want("", "chore(release): v0.0.1")
	r.pass(r.merge())
	changed := r.commitTo("ci: two", workflowDir+"/ci.yaml")
	r.want("", "chore(release): v0.0.1")
	r.untagged("v0.0.1")
	r.pass(changed)
	r.want("v0.0.1", "chore(release): v0.0.1")
	r.tagged("v0.0.1", changed)
}

func TestInterruptedRun(t *testing.T) {
	for _, step := range []string{"release view", "release create", "api --method", "api --paginate", "api repos/{owner}/{repo}/pulls?state=open&base=main&head={owner}:release/next"} {
		r := newRepo(t)
		r.commit("feat: one")
		r.want("", "chore(release): v0.0.1")
		merged := r.merge()
		r.pass(merged)
		r.pass(r.commit("fix: two"))
		t.Setenv("FAIL", step)
		if _, err := r.run(); err == nil {
			t.Fatalf("no error from a failed %s", step)
		}
		t.Setenv("FAIL", "")
		r.want("v0.0.1", "chore(release): v0.0.2")
		r.tagged("v0.0.1", merged)
	}
}

// A version whose publication failed is published along with the next one, even
// when the run that tagged it stopped before the draft.
func TestSkippedPublication(t *testing.T) {
	for _, fail := range []string{"", "release create"} {
		r := newRepo(t)
		r.commit("feat!: one")
		r.want("", "chore(release): v0.0.1")
		r.pass(r.merge())
		// A draft that a person made has no tag yet.
		r.write(filepath.Join(r.state, "releases", "v9.0.0"), "true\n")
		t.Setenv("FAIL", fail)
		if _, err := r.run(); (err == nil) != (fail == "") {
			t.Fatal(err)
		}
		t.Setenv("FAIL", "")
		r.commit("fix: two")
		r.pass(r.setVersion("0.0.2"))
		tags, err := r.run()
		if err != nil || tags != "v0.0.2 v0.0.1" {
			t.Fatalf("tags %q, error %v", tags, err)
		}
		r.publish("v0.0.2")
		if tags, err := r.run(); err != nil || tags != "v0.0.1" {
			t.Fatalf("tags %q, error %v", tags, err)
		}
	}
}

func TestEditedVersion(t *testing.T) {
	for edited, ok := range map[string]bool{"0.0.2": true, "0.1.0": true, "1.0.0": true, "0.0.3": false, "0.2.0": false, "v0.1.0": false, "next": false} {
		r := newRepo(t)
		r.commit("feat: one")
		r.pass(r.setVersion("0.0.1"))
		r.want("v0.0.1", "")
		r.publish("v0.0.1")
		r.pass(r.setVersion(edited))
		tag, err := r.run()
		if ok != (err == nil) || ok != (tag == "v"+edited) {
			t.Errorf("%s: tag %q, error %v", edited, tag, err)
		}
	}
}

// Setting VERSION by hand takes the changes that an open release pull request
// was for.
func TestOutdatedPullRequest(t *testing.T) {
	r := newRepo(t)
	r.commit("feat: one")
	r.want("", "chore(release): v0.0.1")
	r.pass(r.setVersion("0.1.0"))
	r.want("v0.1.0", "")
	r.publish("v0.1.0")
	r.commit("feat: two")
	r.want("", "chore(release): v0.2.0")
}

func TestCurrentPullRequest(t *testing.T) {
	r := newRepo(t)
	r.commit("feat: one")
	r.want("", "chore(release): v0.0.1")
	before := r.git("ls-remote", "origin", branch)
	r.commit("fix: two")
	r.want("", "chore(release): v0.0.1")
	if after := r.git("ls-remote", "origin", branch); after != before {
		t.Error("pushed the release branch again without a change")
	}
	if body := r.read("body"); !strings.Contains(body, "- feat: one\n- fix: two") {
		t.Errorf("body: %s", body)
	}
}

// The pull request changes nothing but VERSION, to the version the changes call
// for.
func TestPullRequestIsPutRight(t *testing.T) {
	r := newRepo(t)
	r.commit("feat: one")
	r.pass(r.setVersion("0.1.0"))
	r.want("v0.1.0", "")
	r.publish("v0.1.0")
	r.commit("fix: two")
	r.want("", "chore(release): v0.1.1")
	expect := func(v string) {
		t.Helper()
		if got := r.git("diff", "main...origin/"+branch, "--name-only"); got != versionFile {
			t.Errorf("the pull request changes %s", got)
		}
		if got := r.git("show", "origin/"+branch+":"+versionFile); got != v {
			t.Errorf("the pull request sets %s, want %s", got, v)
		}
	}
	expect("0.1.1")
	r.git("checkout", "--quiet", "-B", "other", "origin/"+branch)
	r.commit("fix: three")
	r.git("push", "--quiet", "origin", "other:"+branch)
	r.git("checkout", "--quiet", "main")
	r.want("", "chore(release): v0.1.1")
	expect("0.1.1")
	r.commit("feat: four")
	r.want("", "chore(release): v0.2.0")
	expect("0.2.0")
}

func TestLastTag(t *testing.T) {
	r := newRepo(t)
	for _, tag := range []string{"v0.0.9", "v0.0.10", "v0.0.2", "v1", "v0.0.11-rc.1"} {
		r.git("tag", tag)
	}
	if v, err := lastTag("HEAD"); err != nil || v != (version{0, 0, 10}) {
		t.Errorf("got %v, %v", v, err)
	}
}

func TestHostileMessages(t *testing.T) {
	r := newRepo(t)
	r.commit("fix: $(touch pwned) `touch pwned` ; touch pwned\n\nx\x1ey\x1f\ntags=v9.9.9")
	r.commit("fix: --draft=false")
	r.commit("fix: a\rtags=v9.9.9")
	r.want("", "chore(release): v0.0.1")
	merged := r.merge()
	r.pass(merged)
	r.want("v0.0.1", "chore(release): v0.0.1")
	r.tagged("v0.0.1", merged)
	if tags := r.git("ls-remote", "--tags", "origin"); strings.Count(tags, "refs/tags/") != 1 {
		t.Errorf("tags: %s", tags)
	}
	if _, err := os.Stat("pwned"); err == nil {
		t.Error("a commit message ran as a command")
	}
}

// A package that golyze does not link would call for a release that brings
// users nothing, and one that is excluded by mistake would never be released.
func TestShippedPackages(t *testing.T) {
	list := func(args ...string) []string {
		cmd := exec.Command("go", append([]string{"list"}, args...)...)
		cmd.Dir = ".."
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.Fields(string(out))
	}
	linked := list("-deps", "./cmd/golyze")
	excluded := func(rel string) bool {
		return slices.ContainsFunc(shipped, func(spec string) bool {
			dir, ok := strings.CutPrefix(spec, ":(exclude)internal/")
			return ok && strings.HasPrefix(rel+"/", "internal/"+dir+"/")
		})
	}
	for _, dir := range list("-f", "{{if .GoFiles}}{{.ImportPath}}{{end}}", "./cmd/...", "./golyzemain/...", "./internal/...") {
		rel := strings.TrimPrefix(dir, "github.com/golyze/golyze/")
		switch links := slices.Contains(linked, dir); {
		case !links && !excluded(rel):
			t.Errorf("golyze does not link %s: exclude it from shipped in release/main.go", rel)
		case links && excluded(rel):
			t.Errorf("golyze links %s: do not exclude it from shipped in release/main.go", rel)
		}
	}
}

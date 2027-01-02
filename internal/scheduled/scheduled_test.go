package scheduled

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fakeGitHub is the part of GitHub's API that the package uses.
type fakeGitHub struct {
	t        *testing.T
	issues   []map[string]any // by number - 1
	comments []string
	workflow string
	runs     string // those that succeeded
	done     string // the last one that ended; empty means that it succeeded
}

func (f *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	reply := func(v any) {
		if err := json.NewEncoder(w).Encode(v); err != nil {
			f.t.Error(err)
		}
	}
	var sent map[string]any
	if r.Method != http.MethodGet {
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			f.t.Error(err)
		}
	}
	path := strings.TrimPrefix(r.URL.Path, "/repos/o/r")
	number, action, _ := strings.Cut(strings.TrimPrefix(path, "/issues/"), "/")
	n, _ := strconv.Atoi(number)
	switch {
	case r.Method == http.MethodGet && path == "/issues":
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		newest := slices.Clone(f.issues)
		slices.Reverse(newest)
		reply(slices.Concat(newest[min(len(newest), (page-1)*100):min(len(newest), page*100)], []map[string]any{}))
	case r.Method == http.MethodPost && path == "/issues":
		if sent["type"] != "Task" {
			f.t.Errorf("the issue has the type %v", sent["type"])
		}
		f.add(sent["title"].(string), sent["body"].(string), author)
		reply(f.issues[len(f.issues)-1])
	case r.Method == http.MethodPatch && n > 0:
		maps.Copy(f.issues[n-1], sent)
		reply(f.issues[n-1])
	case r.Method == http.MethodPost && action == "comments":
		f.comments = append(f.comments, fmt.Sprintf("#%d %s", n, sent["body"]))
		reply(sent)
	case strings.HasSuffix(path, "/runs"):
		if r.URL.Query().Get("status") == "completed" {
			fmt.Fprint(w, cmp.Or(f.done, `{"workflow_runs": [{"conclusion": "success"}]}`))
			return
		}
		fmt.Fprint(w, f.runs)
	case strings.HasPrefix(path, "/actions/workflows/") && f.workflow != "":
		fmt.Fprint(w, f.workflow)
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeGitHub) add(title, body, user string) map[string]any {
	// GitHub stores line breaks as it likes.
	i := map[string]any{"number": len(f.issues) + 1, "title": title, "body": strings.ReplaceAll(body, "\n", "\r\n") + "\r\n", "state": "open", "user": map[string]string{"login": user}}
	f.issues = append(f.issues, i)
	return i
}

func (f *fakeGitHub) states() []string {
	var out []string
	for _, i := range f.issues {
		out = append(out, fmt.Sprintf("%s %s", i["title"], i["state"]))
	}
	return out
}

func start(t *testing.T) (*fakeGitHub, *GitHub) {
	f := &fakeGitHub{t: t}
	server := httptest.NewServer(f)
	t.Cleanup(server.Close)
	return f, &GitHub{API: server.URL, Repo: "o/r", Token: "t"}
}

func TestSync(t *testing.T) {
	f, g := start(t)
	report := func(edit func(*Report)) *Report {
		r := &Report{Check: "copies", Subject: "copies", Advice: "ask someone.", Issues: []Issue{
			{Key: "a", Title: "Update a", Body: "Changed.\n\n" + FindingsMark, Findings: "a"},
			{Key: "b", Title: "Update b", Body: "Changed."},
		}}
		if edit != nil {
			edit(r)
		}
		return r
	}
	findings := t.TempDir()
	if err := os.WriteFile(filepath.Join(findings, "a.json"), []byte(`{"Repos": ["x"], "New": [{"Repo": "x", "File": "f.go", "Line": 3, "Linter": "l", "Text": "r: say @someone"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// Issues that look like the check's, but are not.
	f.add("Update a", report(nil).marker("a")+"\nMine.", "someone")
	f.add("Other check", (&Report{Check: "copies-more"}).marker("a"), author)

	step := func(name string, r *Report, want []string, states ...string) {
		t.Helper()
		var got []string
		if err := g.Sync(r, findings, func(line string) { got = append(got, line) }); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: did\n\t%s\nwant\n\t%s", name, strings.Join(got, "\n\t"), strings.Join(want, "\n\t"))
		}
		if all := append([]string{"Update a open", "Other check open"}, states...); !slices.Equal(f.states(), all) {
			t.Errorf("%s: the issues are %q, want %q", name, f.states(), all)
		}
	}
	step("first run", report(nil), []string{"opened #3 for a", "opened #4 for b"}, "Update a open", "Update b open")
	if body := f.issues[2]["body"].(string); !strings.Contains(body, "`l/r`: 1 new, 0 gone") || !strings.Contains(body, "`r: say @someone`") {
		t.Errorf("the issue lacks the findings:\n%s", body)
	}
	step("second run", report(nil), nil, "Update a open", "Update b open")

	f.issues[2]["state"] = "closed"
	step("closed by hand", report(nil), []string{"opened #3 again for a", "commented on #3"}, "Update a open", "Update b open")

	newer := func(r *Report) { r.Issues[1].Title = "Update b again" }
	step("newer release", report(newer), []string{"updated #4 for b"}, "Update a open", "Update b again open")

	step("not looked at", report(func(r *Report) { r.Issues, r.Keep = r.Issues[:1], []string{"b"} }), nil, "Update a open", "Update b again open")

	failed := func(r *Report) {
		r.Issues, r.Failed = r.Issues[:1], []Failure{{Key: "b", Error: "no such host @someone"}}
	}
	step("unreachable", report(failed), []string{"opened #5 for unchecked"}, "Update a open", "Update b again open", "Some copies could not be checked open")
	if body := f.issues[4]["body"].(string); !strings.Contains(body, "- `b`: `no such host @someone`") || !strings.Contains(body, "If the error stays, ask someone.") {
		t.Errorf("the issue does not name what failed and what to do:\n%s", body)
	}

	step("failed before, and not looked at since", report(func(r *Report) { r.Issues, r.Keep = r.Issues[:1], []string{"b"} }), nil,
		"Update a open", "Update b again open", "Some copies could not be checked open")

	settled := func(r *Report) { r.Issues = r.Issues[:1] }
	step("settled", report(settled), []string{"closed #4 for b", "commented on #4", "closed #5 for unchecked", "commented on #5"},
		"Update a open", "Update b again closed", "Some copies could not be checked closed")
	step("still settled", report(settled), nil, "Update a open", "Update b again closed", "Some copies could not be checked closed")

	step("next release", report(newer), []string{"opened #4 again for b", "commented on #4"},
		"Update a open", "Update b again open", "Some copies could not be checked closed")

	many := report(func(r *Report) {
		for i := range maxNew + 1 {
			r.Issues = append(r.Issues, Issue{Key: fmt.Sprint("k", i), Title: "t", Body: "b"})
		}
	})
	before := f.states()
	if err := g.Sync(many, findings, func(string) {}); err == nil || !slices.Equal(f.states(), before) {
		t.Errorf("too many new issues: got the error %v and the issues %q", err, f.states())
	}
}

func TestIssuesOfTheCheck(t *testing.T) {
	f, g := start(t)
	r := &Report{Check: "copies", Subject: "copies"}
	f.add("The first", r.marker("a"), author)
	for range 150 {
		f.add("Another", "", author)
	}
	f.add("A pull request", r.marker("b"), author)["pull_request"] = map[string]any{}
	if err := g.Sync(r, "", func(string) {}); err != nil {
		t.Fatal(err)
	}
	if first, last := f.issues[0]["state"], f.issues[151]["state"]; first != "closed" || last != "open" {
		t.Errorf("the issue on the second page is %v, and the pull request %v", first, last)
	}
}

func TestFindingsThatAreMissing(t *testing.T) {
	r := &Report{Check: "copies", Subject: "copies", Issues: []Issue{{Key: "a", Title: "t", Body: FindingsMark, Findings: "a"}}}
	dir := t.TempDir()
	for name, content := range map[string]string{"no file": "", "not JSON": "x", "empty": "{}", "an error": `{"Error": "does not build"}`} {
		if content != "" {
			if err := os.WriteFile(filepath.Join(dir, "a.json"), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if body := r.wanted(dir, nil)[0].Body; !strings.Contains(body, "**The findings could not be compared**") {
			t.Errorf("%s: the issue says\n%s", name, body)
		}
		_ = os.Remove(filepath.Join(dir, "a.json"))
	}
	for _, tt := range []struct {
		total int
		want  string
	}{
		{2, "None of the 2 findings on `x` differs."},
		{0, "**The linters find nothing on `x` with either version**, so this does not show whether they changed."},
	} {
		if got := (Findings{Repos: []string{"x"}, Total: tt.total}).Markdown(); got != tt.want {
			t.Errorf("without a difference: %q", got)
		}
	}
}

// Every line of a body has its code spans closed, whatever upstream calls things.
func TestCodeSpansStayClosed(t *testing.T) {
	long := strings.Repeat("@someone [x](https://example.com) ", 3000)
	dir := t.TempDir()
	data, err := json.Marshal(Findings{Repos: []string{"@someone"}, New: []Finding{{Repo: long, File: long, Linter: long, Text: long}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	r := &Report{Check: "copies", Subject: "copies", Issues: []Issue{
		{Key: "a", Title: "t", Body: "- New: " + Code("rule "+FindingsMark) + "\n\n" + FindingsMark, Findings: "a"},
		{Key: "b", Title: "t", Body: strings.Repeat("- "+Code(long)+"\n", 100)},
	}}
	for _, i := range r.wanted(dir, nil) {
		if len(i.Body) > 65536 {
			t.Errorf("%s: %d bytes are too many for GitHub", i.Key, len(i.Body))
		}
		for l := range strings.SplitSeq(i.Body, "\n") {
			outside := ""
			for n, part := range strings.Split(l, "`") {
				if n%2 == 0 {
					outside += part
				}
			}
			if strings.Count(l, "`")%2 != 0 || strings.Contains(outside, "@someone") {
				t.Errorf("%s: text of upstream is outside a code span: %s", i.Key, Shorten(l, 200))
			}
		}
	}
}

func TestReportIsRefused(t *testing.T) {
	issue := Issue{Key: "a", Title: "t", Body: "b"}
	for name, r := range map[string]Report{
		"a check with a space":       {Check: "a b", Subject: "s"},
		"a key that ends the marker": {Check: "c", Subject: "s", Issues: []Issue{{Key: "a-->", Title: "t", Body: "b"}}},
		"no place for the findings":  {Check: "c", Subject: "s", Issues: []Issue{{Key: "a", Title: "t", Body: "b " + FindingsMark, Findings: "a"}}},
		"a reserved key":             {Check: "c", Subject: "s", Keep: []string{unchecked}},
		"two issues with one key":    {Check: "c", Subject: "s", Issues: []Issue{issue, issue}},
		"an issue that is kept":      {Check: "c", Subject: "s", Issues: []Issue{issue}, Keep: []string{"a"}},
	} {
		if err := r.Write(filepath.Join(t.TempDir(), "r.json")); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	r := Report{Check: "c", Subject: "s", Issues: []Issue{issue}, Failed: []Failure{{Key: "a", Error: "in part"}}}
	name := filepath.Join(t.TempDir(), "r.json")
	if err := r.Write(name); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadReport(name); err != nil || !reflect.DeepEqual(*got, r) {
		t.Errorf("read %+v, %v; want %+v", got, err, r)
	}
}

func TestCode(t *testing.T) {
	for text, want := range map[string]string{
		"@someone":          "`@someone`",
		"a `b` c":           "`` a `b` c ``",
		"``":                "``` `` ```",
		"two\nlines\t here": "`two lines here`",
	} {
		if got := Code(text); got != want {
			t.Errorf("Code(%q) = %s, want %s", text, got, want)
		}
	}
}

func TestCodeBlock(t *testing.T) {
	for text, want := range map[string]string{
		"a\r\nb\n":        "```go\na\nb\n```",
		"```\n@someone":   "````go\n```\n@someone\n````",
		"``\r`\n@someone": "````go\n```\n@someone\n````",
	} {
		if got := CodeBlock("go", text); got != want {
			t.Errorf("CodeBlock(%q) = %s, want %s", text, got, want)
		}
	}
}

func TestLastRun(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	const active = `{"state": "active", "created_at": "2026-12-01T00:00:00Z"}`
	for _, tt := range []struct {
		name, workflow, runs, done, want string
		maxAge                           time.Duration
	}{
		{name: "recent", workflow: active, runs: `{"workflow_runs": [{"created_at": "2026-12-22T01:00:00Z"}]}`},
		{name: "failed since", workflow: active, runs: `{"workflow_runs": [{"created_at": "2026-12-23T01:00:00Z"}]}`, done: `{"workflow_runs": [{"created_at": "2026-12-24T01:00:00Z", "conclusion": "failure", "html_url": "https://x/1"}]}`, want: "on 2026-12-24, ended with failure: https://x/1"},
		{name: "new and failed", workflow: `{"state": "active", "created_at": "2026-12-23T00:00:00Z"}`, runs: `{"workflow_runs": []}`, done: `{"workflow_runs": [{"created_at": "2026-12-24T01:00:00Z", "conclusion": "timed_out"}]}`, want: "ended with timed_out"},
		{name: "weekly", workflow: active, runs: `{"workflow_runs": [{"created_at": "2026-12-17T01:00:00Z"}]}`, maxAge: 10 * day},
		{name: "weekly and old", workflow: active, runs: `{"workflow_runs": [{"created_at": "2026-12-10T01:00:00Z"}]}`, maxAge: 10 * day, want: "more than 10 days ago"},
		{name: "old", workflow: active, runs: `{"workflow_runs": [{"created_at": "2026-12-20T01:00:00Z"}]}`, want: "last successful scheduled run was on 2026-12-20"},
		{name: "never", workflow: active, runs: `{"workflow_runs": []}`, want: "no successful scheduled run since it was added on 2026-12-01"},
		{name: "new", workflow: `{"state": "active", "created_at": "2026-12-23T00:00:00Z"}`, runs: `{"workflow_runs": []}`, done: `{"workflow_runs": []}`},
		{name: "turned off", workflow: `{"state": "disabled_inactivity", "created_at": "2026-12-01T00:00:00Z"}`, want: "disabled_inactivity"},
		{name: "not on main yet"},
	} {
		f, g := start(t)
		f.workflow, f.runs, f.done = tt.workflow, tt.runs, tt.done
		got, err := g.LastRun(Check{"w.yaml", cmp.Or(tt.maxAge, 3*day)}, now)
		if err != nil || (tt.want == "") != (got == "") || !strings.Contains(got, tt.want) {
			t.Errorf("%s: got %q, %v; want %q", tt.name, got, err, tt.want)
		}
	}
	f, g := start(t)
	f.workflow, f.runs = active, "x"
	if _, err := g.LastRun(Check{"w.yaml", 3 * day}, now); err == nil {
		t.Error("an answer that is not JSON: no error")
	}
}

func TestChecks(t *testing.T) {
	const dir = "../../.github/workflows"
	checks, err := Checks(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []Check{{"bench.yaml", 3 * day}, {"stdfacts.yaml", 3 * day}, {"upstream-copies.yaml", 3 * day}, {"benchmarks-page.yaml", 10 * day}} {
		if !slices.Contains(checks, want) {
			t.Errorf("%v is not among the checks %v", want, checks)
		}
	}
	// No run writes the issues of a workflow that has no schedule.
	dir2 := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir2, "w.yaml"), []byte("jobs:\n  issues:\n    uses: $/.github/workflows/"+IssuesWorkflow+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Checks(dir2); err == nil {
		t.Error("issues without a schedule: no error")
	}
}

// The job that may write issues builds these packages.
func TestStandardLibraryOnly(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", "./...").Output()
	if err != nil {
		t.Fatal(err)
	}
	for p := range strings.FieldsSeq(string(out)) {
		if !strings.HasPrefix(p, "github.com/golyze/golyze/internal/scheduled") {
			t.Errorf("internal/scheduled depends on %s: the job that may write issues must run nothing but it and the standard library", p)
		}
	}
}

package scheduled

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// MaxAge is how old the last successful scheduled run of a check may be.
const MaxAge = 3 * 24 * time.Hour

// IssuesWorkflow is the reusable workflow that turns a report into issues. A
// workflow that calls it is a scheduled check, and LastRun watches it.
const IssuesWorkflow = "scheduled-issues.yaml"

var callsIssues = regexp.MustCompile(`(?m)^\s*uses: \S+/` + regexp.QuoteMeta(IssuesWorkflow) + `\s*$`)

// Checks lists the workflow files in dir that call IssuesWorkflow.
func Checks(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if filepath.Ext(e.Name()) != ".yaml" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		if callsIssues.Match(data) {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

// LastRun returns why the check in the workflow file does not run as it should,
// or "" when it does.
func (g *GitHub) LastRun(file string, now time.Time) (string, error) {
	var workflow struct {
		State   string
		Created time.Time `json:"created_at"`
	}
	path := "/actions/workflows/" + url.PathEscape(file)
	if err := g.do(http.MethodGet, path, nil, &workflow); errors.Is(err, errNotFound) {
		return "", nil // GitHub knows it only once it is on the default branch
	} else if err != nil {
		return "", err
	}
	if workflow.State != "active" {
		return fmt.Sprintf("GitHub no longer runs it on its schedule (%s). `gh workflow enable %s` turns it on again.", workflow.State, file), nil
	}
	var runs struct {
		Runs []struct {
			Created time.Time `json:"created_at"`
		} `json:"workflow_runs"`
	}
	if err := g.do(http.MethodGet, path+"/runs?event=schedule&status=success&per_page=1", nil, &runs); err != nil {
		return "", err
	}
	last, what := workflow.Created, "It has had no successful scheduled run since it was added on "
	if len(runs.Runs) > 0 {
		last, what = runs.Runs[0].Created, "Its last successful scheduled run was on "
	}
	if now.Sub(last) <= MaxAge {
		return "", nil
	}
	return fmt.Sprintf("%s%s, more than %d days ago, so upstream changes may go unnoticed. `gh run list --workflow %s` shows its runs.",
		what, last.UTC().Format(time.DateOnly), int(MaxAge.Hours()/24), file), nil
}

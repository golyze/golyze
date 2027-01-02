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

// IssuesWorkflow is the reusable workflow that turns a report into issues.
const IssuesWorkflow = "scheduled-issues.yaml"

var (
	callsIssues = regexp.MustCompile(`(?m)^\s*uses: \S+/` + regexp.QuoteMeta(IssuesWorkflow) + `\s*$`)
	onSchedule  = regexp.MustCompile(`(?m)^  schedule:\s*$`)
	weekly      = regexp.MustCompile(`(?m)^\s*- cron: "\S+ \S+ \S+ \S+ [^\s*]+"\s*$`)
)

// Check is a workflow that runs on a schedule.
type Check struct {
	// File is the name of its workflow file.
	File string
	// MaxAge is how old its last successful scheduled run may be.
	MaxAge time.Duration
}

const day = 24 * time.Hour

// Checks lists the workflows in dir that have a schedule. They are not only those that call
// IssuesWorkflow: nobody is told when one of the others fails.
func Checks(dir string) ([]Check, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []Check
	for _, e := range entries {
		if filepath.Ext(e.Name()) != ".yaml" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		if !onSchedule.Match(data) {
			if callsIssues.Match(data) {
				return nil, fmt.Errorf("%s calls %s and has no schedule", e.Name(), IssuesWorkflow)
			}
			continue
		}
		c := Check{File: e.Name(), MaxAge: 3 * day}
		if weekly.Match(data) {
			c.MaxAge = 10 * day
		}
		out = append(out, c)
	}
	return out, nil
}

// LastRun returns why the check does not run as it should, or "" when it does.
func (g *GitHub) LastRun(c Check, now time.Time) (string, error) {
	var workflow struct {
		State   string
		Created time.Time `json:"created_at"`
	}
	path := "/actions/workflows/" + url.PathEscape(c.File)
	if err := g.do(http.MethodGet, path, nil, &workflow); errors.Is(err, errNotFound) {
		return "", nil // GitHub knows it only once it is on the default branch
	} else if err != nil {
		return "", err
	}
	if workflow.State != "active" {
		return fmt.Sprintf("GitHub no longer runs it on its schedule (%s). `gh workflow enable %s` turns it on again.", workflow.State, c.File), nil
	}
	type run struct {
		Created    time.Time `json:"created_at"`
		Conclusion string
		URL        string `json:"html_url"`
	}
	newest := func(status string) (run, error) {
		var runs struct {
			Runs []run `json:"workflow_runs"`
		}
		err := g.do(http.MethodGet, path+"/runs?event=schedule&status="+status+"&per_page=1", nil, &runs)
		if err != nil || len(runs.Runs) == 0 {
			return run{}, err
		}
		return runs.Runs[0], nil
	}
	success, err := newest("success")
	if err != nil {
		return "", err
	}
	last, what := workflow.Created, "It has had no successful scheduled run since it was added on "
	if !success.Created.IsZero() {
		last, what = success.Created, "Its last successful scheduled run was on "
	}
	if now.Sub(last) <= c.MaxAge {
		// A success can follow a failure that nobody looked at: the night after Bench finds
		// golyze slower, it compares two builds that are both slow.
		done, err := newest("completed")
		if err != nil || done.Conclusion == "" || done.Conclusion == "success" {
			return "", err
		}
		return fmt.Sprintf("Its last scheduled run, on %s, ended with %s: %s", done.Created.UTC().Format(time.DateOnly), done.Conclusion, done.URL), nil
	}
	return fmt.Sprintf("%s%s, more than %d days ago, so what it looks for may go unnoticed. `gh run list --workflow %s` shows its runs.",
		what, last.UTC().Format(time.DateOnly), int(c.MaxAge/day), c.File), nil
}

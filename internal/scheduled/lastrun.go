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

// IssuesWorkflow is the reusable workflow that turns a report into issues. A
// workflow that calls it is a scheduled check, and LastRun watches it.
const IssuesWorkflow = "scheduled-issues.yaml"

var (
	callsIssues = regexp.MustCompile(`(?m)^\s*uses: \S+/` + regexp.QuoteMeta(IssuesWorkflow) + `\s*$`)
	weekly      = regexp.MustCompile(`(?m)^\s*- cron: "\S+ \S+ \S+ \S+ [^\s*]+"\s*$`)
)

// Check is a scheduled check.
type Check struct {
	// File is the name of its workflow file.
	File string
	// MaxAge is how old its last successful scheduled run may be.
	MaxAge time.Duration
}

const day = 24 * time.Hour

// Checks lists the workflows in dir that call IssuesWorkflow.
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
		if !callsIssues.Match(data) {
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
	if now.Sub(last) <= c.MaxAge {
		return "", nil
	}
	return fmt.Sprintf("%s%s, more than %d days ago, so what it looks for may go unnoticed. `gh run list --workflow %s` shows its runs.",
		what, last.UTC().Format(time.DateOnly), int(c.MaxAge/day), c.File), nil
}

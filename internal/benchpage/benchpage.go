// Package benchpage writes docs/benchmarks.md from the measurements in
// benchmarks.json, which `go run ./bench page` takes from a run of the
// Bench tools workflow.
package benchpage

import (
	"bytes"
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"os"
	"slices"
	"strings"
	"text/template"
)

// File is benchmarks.json, from the root of the repository.
const File = "internal/benchpage/benchmarks.json"

// Data is what File holds.
type Data struct {
	Golyze      string `json:"golyze"` // the release that was measured, such as v0.1.0
	Go          string `json:"go"`     // whose go vet was measured
	Staticcheck string `json:"staticcheck"`
	Repos       []Repo `json:"repos"`
}

// Repo is what one runner measured in a repository.
type Repo struct {
	Name string `json:"name"`
	Run  string `json:"run"`  // the URL of the workflow run
	Date string `json:"date"` // as in 2026-12-29
	CPU  string `json:"cpu"`
	// Seconds are the wall times by tool and scenario.
	Seconds map[string]map[string][]float64 `json:"seconds"`
}

// Column is a tool with a scenario of the page. A repository without times for
// one of them has no complete row.
type Column struct{ Tool, Scenario string }

const (
	golyze    = "golyze"
	published = "published-" // before the scenarios with the published analyzers
)

// Columns are what the page shows.
func Columns() []Column {
	var out []Column
	for _, scenario := range []string{"dev-cold", "warm", "edit-append", "edit-api"} {
		for _, tool := range []string{golyze, "go-vet", "staticcheck"} {
			out = append(out, Column{tool, scenario})
		}
	}
	out = append(out, Column{golyze, "edit-shift"})
	for _, scenario := range []string{"warm", "edit-append", "edit-shift", "edit-api"} {
		out = append(out, Column{golyze, published + scenario})
	}
	return out
}

// Read reads the file that Write wrote.
func Read(name string) (*Data, error) {
	text, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	d := &Data{}
	if err := json.Unmarshal(text, d); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return d, nil
}

// Write writes a line for each repository, so that a diff shows which of them
// were measured again.
func (d *Data) Write(name string) error {
	var b bytes.Buffer
	fmt.Fprintf(&b, "{\n  \"golyze\": %q,\n  \"go\": %q,\n  \"staticcheck\": %q,\n  \"repos\": [\n", d.Golyze, d.Go, d.Staticcheck)
	for i, r := range d.Repos {
		line, err := json.Marshal(r)
		if err != nil {
			return err
		}
		b.WriteString("    ")
		b.Write(line)
		if i < len(d.Repos)-1 {
			b.WriteByte(',')
		}
		b.WriteByte('\n')
	}
	b.WriteString("  ]\n}\n")
	return os.WriteFile(name, b.Bytes(), 0o644)
}

// Missing are the columns that the repository has no times for.
func (r Repo) Missing() (out []Column) {
	for _, c := range Columns() {
		if len(r.Seconds[c.Tool][c.Scenario]) == 0 {
			out = append(out, c)
		}
	}
	return out
}

// median is that of the times of a column.
func (r Repo) median(c Column) float64 { return median(r.Seconds[c.Tool][c.Scenario]) }

func median(xs []float64) float64 {
	s := slices.Sorted(slices.Values(xs))
	if len(s) == 0 {
		return math.NaN()
	}
	return (s[(len(s)-1)/2] + s[len(s)/2]) / 2
}

// SlowestEdit is golyze's longest median time after an edit, without the
// published analyzers. README.md gives a bound for it.
func (d *Data) SlowestEdit() float64 {
	_, most := d.bounds("edit-append", "edit-shift", "edit-api")
	return most
}

func (d *Data) bounds(scenarios ...string) (least, most float64) {
	least = math.Inf(1)
	for _, r := range d.Repos {
		for _, s := range scenarios {
			m := r.median(Column{golyze, s})
			least, most = min(least, m), max(most, m)
		}
	}
	return least, most
}

// samplesOf is how many times the page says that a tool ran.
func samplesOf(repo, scenario string) int {
	switch {
	case scenario == "dev-cold":
		return 5
	case repo == "tailscale":
		return 10
	}
	return 20
}

//go:embed page.md.tmpl
var pageText string

// Page is the text of docs/benchmarks.md. Whatever a new measurement can change
// comes from the data, and the reasons for it are the template's.
func (d *Data) Page() (string, error) {
	if len(d.Repos) == 0 {
		return "", fmt.Errorf("no repository was measured")
	}
	for _, r := range d.Repos {
		if missing := r.Missing(); len(missing) > 0 {
			return "", fmt.Errorf("%s has no times for %v", r.Name, missing)
		}
		for _, c := range Columns() {
			if got, want := len(r.Seconds[c.Tool][c.Scenario]), samplesOf(r.Name, c.Scenario); got != want {
				return "", fmt.Errorf("%s has %d times of %s for %s, and the page says %d: measure it again", r.Name, got, c.Tool, c.Scenario, want)
			}
		}
	}
	page := *d
	// The largest first, by a time that is mostly the size of the code.
	page.Repos = slices.SortedStableFunc(slices.Values(d.Repos), func(a, b Repo) int {
		c := Column{"staticcheck", "dev-cold"}
		return cmp.Compare(b.median(c), a.median(c))
	})
	t, err := template.New("page").Funcs(template.FuncMap{
		"between": page.rangeOf,
		"median":  func(s string) string { return seconds(page.medianOf(Column{golyze, s})) },
		"slowest": func(s string) string { _, most := page.bounds(s); return seconds(most) },
		"table":   page.table,
		"above":   page.above,
		"shifted": page.shifted,
		"runs":    page.runs,
		"samples": samplesOf,
	}).Parse(pageText)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if err := t.Execute(&b, page); err != nil {
		return "", err
	}
	return b.String(), nil
}

// seconds has as many digits as a time of that length is worth.
func seconds(s float64) string {
	if s >= 10 {
		return fmt.Sprintf("%.1f", s)
	}
	return fmt.Sprintf("%.2f", s)
}

// times says how many times as long as golyze a tool took.
func times(ratio float64) string {
	if ratio >= 10 {
		return fmt.Sprintf("%.0f×", ratio)
	}
	return fmt.Sprintf("%.1f×", ratio)
}

func (d *Data) medianOf(c Column) float64 {
	var all []float64
	for _, r := range d.Repos {
		all = append(all, r.median(c))
	}
	return median(all)
}

func (d *Data) rangeOf(scenarios ...string) string {
	least, most := d.bounds(scenarios...)
	return seconds(least) + " to " + seconds(most)
}

// table has a row for each repository and one for the medians. Each other tool
// has its time and, in parentheses, how that compares with golyze's: seconds
// change with the CPU that a runner has, and that ratio hardly does.
func (d *Data) table(scenario string, withPublished bool) string {
	columns := []Column{{golyze, scenario}}
	head := "| Repository | golyze |"
	if withPublished {
		columns = append(columns, Column{golyze, published + scenario})
		head += " golyze with published analyzers |"
	}
	columns = append(columns, Column{"go-vet", scenario}, Column{"staticcheck", scenario})
	head += " go vet | staticcheck |"
	var b strings.Builder
	b.WriteString(head + "\n|" + strings.Repeat("---|", len(columns)+1) + "\n")
	row := func(name string, value func(Column) float64) {
		fmt.Fprintf(&b, "| %s |", name)
		for _, c := range columns {
			b.WriteString(" " + seconds(value(c)))
			if c.Tool != golyze {
				b.WriteString(" (" + times(value(c)/value(columns[0])) + ")")
			}
			b.WriteString(" |")
		}
		b.WriteByte('\n')
	}
	for _, r := range d.Repos {
		row(r.Name, r.median)
	}
	row("**median**", d.medianOf)
	return strings.TrimSuffix(b.String(), "\n")
}

// above lists the repositories where golyze's time is above the limit as the
// page prints it.
func (d *Data) above(limit float64, scenario string) string {
	var out []string
	for _, r := range d.Repos {
		if m := r.median(Column{golyze, scenario}); math.Round(m*100) > math.Round(limit*100) {
			out = append(out, fmt.Sprintf("%s (%s)", r.Name, seconds(m)))
		}
	}
	return join(out)
}

// shifted lists where a line inserted in the middle of a file takes clearly
// longer than a comment at its end.
func (d *Data) shifted() string {
	var out []string
	for _, r := range d.Repos {
		for _, prefix := range []string{"", published} {
			m := r.median(Column{golyze, prefix + "edit-shift"})
			if m <= 1.5*r.median(Column{golyze, prefix + "edit-append"}) {
				continue
			}
			with := ""
			if prefix != "" {
				with = " with the published analyzers"
			}
			out = append(out, fmt.Sprintf("%s%s (%s)", r.Name, with, seconds(m)))
		}
	}
	return join(out)
}

func join(xs []string) string {
	switch len(xs) {
	case 0:
		return ""
	case 1:
		return xs[0]
	}
	return strings.Join(xs[:len(xs)-1], ", ") + " and " + xs[len(xs)-1]
}

// runs has the dates of the measurements, with links to the workflow runs.
func (d *Data) runs() string {
	byDate := map[string][]string{}
	for _, r := range d.Repos {
		if !slices.Contains(byDate[r.Date], r.Run) {
			byDate[r.Date] = append(byDate[r.Date], r.Run)
		}
	}
	var out []string
	for _, date := range slices.Sorted(maps.Keys(byDate)) {
		urls := slices.Sorted(slices.Values(byDate[date]))
		if len(urls) == 1 {
			out = append(out, fmt.Sprintf("[%s](%s)", date, urls[0]))
			continue
		}
		var links []string
		for i, url := range urls {
			links = append(links, fmt.Sprintf("[run %d](%s)", i+1, url))
		}
		out = append(out, fmt.Sprintf("%s (%s)", date, join(links)))
	}
	return join(out)
}

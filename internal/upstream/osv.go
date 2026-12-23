package upstream

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
)

// OSV asks the OSV database, https://osv.dev, for known vulnerabilities.
type OSV struct {
	URL string // such as https://api.osv.dev
}

// Vulnerability is a known vulnerability of a module.
type Vulnerability struct {
	ID      string
	Aliases []string
	Summary string
	// Fixed are the versions that fix it.
	Fixed []string
}

// osvID matches the IDs that an issue can show as they are.
var osvID = regexp.MustCompile(`^[A-Za-z0-9-]+$`)

// names reports whether id is one of the vulnerability's.
func (v Vulnerability) names(id string) bool { return v.ID == id || slices.Contains(v.Aliases, id) }

// Vulnerabilities returns those of a module at a version. The entries that
// several databases have for one vulnerability are one, Go's when it has one.
func (o OSV) Vulnerabilities(ctx context.Context, m Module) ([]Vulnerability, error) {
	type event struct{ Fixed string }
	type entry struct {
		ID, Summary string
		Aliases     []string
		Withdrawn   string
		Affected    []struct {
			Package struct{ Name string }
			Ranges  []struct{ Events []event }
		}
	}
	var entries []entry
	for token := ""; ; {
		var page struct {
			Vulns []entry
			Next  string `json:"next_page_token"`
		}
		if err := retry(ctx, func() error {
			return o.post(ctx, map[string]any{
				"package":    map[string]string{"ecosystem": "Go", "name": m.Module},
				"version":    strings.TrimPrefix(m.Version, "v"),
				"page_token": token,
			}, &page)
		}); err != nil {
			return nil, err
		}
		entries = append(entries, page.Vulns...)
		if page.Next == "" {
			break
		}
		if page.Next == token {
			return nil, errors.New("OSV answered with the same page again")
		}
		token = page.Next
	}
	rank := func(id string) int {
		if strings.HasPrefix(id, "GO-") {
			return 0
		}
		return 1
	}
	slices.SortFunc(entries, func(a, b entry) int { return cmp.Or(rank(a.ID)-rank(b.ID), strings.Compare(a.ID, b.ID)) })

	var out []Vulnerability
	for _, e := range entries {
		if e.Withdrawn != "" {
			continue
		}
		if !osvID.MatchString(e.ID) {
			return nil, fmt.Errorf("OSV answered with the ID %q, which is none", e.ID)
		}
		v := Vulnerability{ID: e.ID, Aliases: slices.Sorted(slices.Values(e.Aliases)), Summary: e.Summary}
		for _, a := range e.Affected {
			if a.Package.Name != m.Module {
				continue
			}
			for _, r := range a.Ranges {
				for _, ev := range r.Events {
					if ev.Fixed != "" && !slices.Contains(v.Fixed, "v"+ev.Fixed) {
						v.Fixed = append(v.Fixed, "v"+ev.Fixed)
					}
				}
			}
		}
		same := slices.IndexFunc(out, func(o Vulnerability) bool {
			return o.names(v.ID) || slices.ContainsFunc(v.Aliases, o.names)
		})
		if same < 0 {
			out = append(out, v)
			continue
		}
		first := &out[same]
		first.Summary = cmp.Or(first.Summary, v.Summary)
		for _, id := range append(v.Aliases, v.ID) {
			if !first.names(id) {
				first.Aliases = append(first.Aliases, id)
			}
		}
		slices.Sort(first.Aliases)
		if len(first.Fixed) == 0 {
			first.Fixed = v.Fixed
		}
	}
	return out, nil
}

var osvClient = &http.Client{Timeout: 15 * time.Second}

func (o OSV) post(ctx context.Context, query, answer any) error {
	data, err := json.Marshal(query)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.URL+"/v1/query", bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := osvClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("asking OSV: %s", res.Status)
	}
	return json.Unmarshal(body, answer)
}

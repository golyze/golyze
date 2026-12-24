package scheduled

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// author is the only account whose issues Sync touches: anyone can open an issue
// with the marker of a check.
const author = "github-actions[bot]"

// maxNew limits the issues that one run opens, in case a check goes wrong.
const maxNew = 20

// GitHub cuts nothing: it refuses a body of more than 65536 characters.
const maxBody = 60000

const footer = "\n\n---\nA scheduled check writes this text again on each run, so write comments instead of editing it. The issue closes by itself when nothing is left to do."

func (r *Report) marker(key string) string {
	return fmt.Sprintf("<!-- golyze-scheduled-check: %s %s -->", r.Check, key)
}

// keyOf returns the key of an issue of the check, or "".
func (r *Report) keyOf(i existing) string {
	first, _, _ := strings.Cut(normalize(i.Body), "\n")
	key, ok := strings.CutPrefix(first, "<!-- golyze-scheduled-check: "+r.Check+" ")
	if !ok || i.User.Login != author || i.PullRequest != nil {
		return ""
	}
	return strings.TrimSuffix(key, " -->")
}

// normalize undoes what storing a body on GitHub may change.
func normalize(body string) string {
	return strings.TrimSpace(strings.ReplaceAll(body, "\r\n", "\n"))
}

// failures lists what could not be checked, a line each: Report.Failed, and from
// the open issue about earlier failures those of Report.Keep, which nobody has
// looked at since.
func (r *Report) failures(before existing) []string {
	line := func(key string) string { return "- " + Code(key) + ": " }
	var out []string
	for _, f := range r.Failed {
		out = append(out, line(f.Key)+Code(Shorten(f.Error, 500)))
	}
	if before.State != "open" {
		return out
	}
	for l := range strings.SplitSeq(normalize(before.Body), "\n") {
		if slices.ContainsFunc(r.Keep, func(key string) bool { return strings.HasPrefix(l, line(key)) }) {
			out = append(out, l)
		}
	}
	return out
}

// wanted are the issues that have to be open, with their final text. findings is
// the directory of the files that Issue.Findings names.
func (r *Report) wanted(findings string, failures []string) []Issue {
	var out []Issue
	for _, i := range r.Issues {
		body := i.Body
		if i.Findings != "" {
			// Only a whole line is the mark: upstream can put the text into a name.
			lines := strings.Split(body, "\n")
			if at := slices.Index(lines, FindingsMark); at >= 0 {
				lines[at] = readFindings(findings, i.Findings).Markdown()
			}
			body = strings.Join(lines, "\n")
		}
		out = append(out, Issue{Key: i.Key, Title: i.Title, Body: body})
	}
	if len(failures) > 0 {
		body := fmt.Sprintf("The scheduled check of %s could not look at these, so a change there goes unnoticed. The others were checked.\n\n%s\n\nThe check tries again on its next run. If the error stays, %s",
			r.Subject, strings.Join(failures, "\n"), cmp.Or(r.Advice, "look at it: the project may have moved."))
		out = append(out, Issue{Key: unchecked, Title: fmt.Sprintf("Some %s could not be checked", r.Subject), Body: body})
	}
	for i := range out {
		out[i].Body = r.marker(out[i].Key) + "\n" + limit(out[i].Body) + footer
	}
	return out
}

// limit cuts a body that is too long after a line: a code span that lost its end
// would turn into Markdown.
func limit(body string) string {
	if len(body) <= maxBody {
		return body
	}
	end := max(strings.LastIndex(body[:maxBody], "\n"), 0)
	return body[:end] + "\n\nThe rest is left out, because it is too long for an issue."
}

// Sync opens, updates, closes and opens again the issues of the check, so that
// exactly the wanted ones are open. log gets a line for each change.
func (g *GitHub) Sync(r *Report, findings string, log func(string)) error {
	issues, err := g.issues()
	if err != nil {
		return err
	}
	// The listing starts with the newest, and the oldest issue of a key counts.
	found := map[string]existing{}
	for _, i := range issues {
		if key := r.keyOf(i); key != "" {
			found[key] = i
		}
	}

	wanted := r.wanted(findings, r.failures(found[unchecked]))
	n := 0
	for _, w := range wanted {
		if _, ok := found[w.Key]; !ok {
			n++
		}
	}
	if n > maxNew {
		return fmt.Errorf("the check %s asks for %d new issues, and %d are allowed in one run: nothing was changed", r.Check, n, maxNew)
	}

	keep := map[string]bool{}
	for _, key := range r.Keep {
		keep[key] = true
	}
	for _, f := range r.Failed {
		keep[f.Key] = true
	}
	var errs []error
	do := func(what string, err error) bool {
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", what, err))
			return false
		}
		log(what)
		return true
	}
	for _, w := range wanted {
		keep[w.Key] = true
		i, ok := found[w.Key]
		if !ok {
			number, err := g.create(w.Title, w.Body)
			do(fmt.Sprintf("opened #%d for %s", number, w.Key), err)
			continue
		}
		if i.Title != w.Title || normalize(i.Body) != normalize(w.Body) {
			do(fmt.Sprintf("updated #%d for %s", i.Number, w.Key), g.edit(i.Number, map[string]string{"title": w.Title, "body": w.Body}))
		}
		if i.State == "closed" {
			if do(fmt.Sprintf("opened #%d again for %s", i.Number, w.Key), g.edit(i.Number, map[string]string{"state": "open"})) {
				do(fmt.Sprintf("commented on #%d", i.Number), g.comment(i.Number, "Opened again: the scheduled check still finds something to do here, or found something new. Closing the issue by hand does not settle it. The description says what does."))
			}
		}
	}
	for _, key := range slices.Sorted(maps.Keys(found)) {
		i := found[key]
		if i.State == "open" && !keep[key] {
			if do(fmt.Sprintf("closed #%d for %s", i.Number, key), g.edit(i.Number, map[string]string{"state": "closed", "state_reason": "completed"})) {
				do(fmt.Sprintf("commented on #%d", i.Number), g.comment(i.Number, "Closed: the scheduled check finds nothing left to do here."))
			}
		}
	}
	return errors.Join(errs...)
}

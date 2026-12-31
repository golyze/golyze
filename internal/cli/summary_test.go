package cli

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/golyze/golyze/internal/cachetest"
)

var (
	findingLevel = regexp.MustCompile(`(?m)^(\S.*?:\d+:\d+: )(?:error|warning): `)
	outcomeLine  = regexp.MustCompile(`(?m)^golyze: (?:pass|fail|error): (.*)\n`)
	jsonOutcome  = regexp.MustCompile(`,"Outcome":\{.*\}\}\n$`)
	countedWhat  = regexp.MustCompile(`(\d+) (?:errors?|warnings?)\b`)
)

// summarized is the output of a run without what TestOutcome and
// TestOneLinePerIssue check: the level of each finding, and the outcome apart
// from the findings that it says are not listed. Of those it keeps the number
// of listed findings with them, as in "1 finding (2 in the baseline not shown)".
// The lines of a slow run are left out too, since the output can have standard error.
func summarized(stdout string) string {
	stdout = cachetest.Untimed(stdout)
	if strings.HasPrefix(stdout, "{") {
		return jsonOutcome.ReplaceAllString(stdout, "}\n")
	}
	stdout = findingLevel.ReplaceAllString(stdout, "$1")
	return outcomeLine.ReplaceAllStringFunc(stdout, func(line string) string {
		clauses := strings.Split(outcomeLine.FindStringSubmatch(line)[1], "; ")
		if strings.HasPrefix(clauses[0], "the record ") || strings.HasPrefix(clauses[0], "recorded what ") || strings.HasPrefix(clauses[0], "errors in the code ") || strings.HasSuffix(clauses[0], " recorded") {
			return line // of golyze baseline update
		}
		n := 0
		for _, m := range countedWhat.FindAllStringSubmatch(clauses[0], -1) {
			i, _ := strconv.Atoi(m[1])
			n += i
		}
		for _, c := range clauses[1:] {
			switch {
			case strings.HasPrefix(c, "new since "):
				return strconv.Itoa(n) + " " + c + "\n"
			case strings.HasSuffix(c, " in the baseline not shown"):
				return count(n, "finding") + " (" + c + ")\n"
			}
		}
		return ""
	})
}

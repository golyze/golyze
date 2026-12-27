package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

// The related information of a built-in rule stands below its finding, so that
// one problem is one finding.
func TestRelatedInformationOfABuiltInRule(t *testing.T) {
	const code = "package m\n\nimport (\n\t\"strings\"\n\tstr \"strings\"\n)\n\nfunc F(s string) string { return str.ToUpper(strings.ToUpper(s)) }\n"
	textFormat(t)
	ownGit(t)
	t.Setenv("GOLYZE_CACHE", t.TempDir())
	t.Chdir(t.TempDir())
	put(t, map[string]string{"go.mod": goMod, ".golyze.yaml": "rules:\n  staticcheck/ST1019: error\n", "m.go": code})
	want := "m.go:4:2: ST1019: package \"strings\" is being imported more than once (staticcheck/ST1019)\n\tline 5: other import of \"strings\"\n"
	for range 2 { // the second time from the cache
		if code, stdout, stderr := run("run"); code != 1 || !strings.HasPrefix(stdout, want) {
			t.Errorf("exit %d, %s\nwant\n%s%s", code, stdout, want, stderr)
		}
	}
	var out struct{ Issues []struct{ Note string } }
	if _, stdout, _ := run("run", "--format=json"); json.Unmarshal([]byte(stdout), &out) != nil || len(out.Issues) != 1 || out.Issues[0].Note != `line 5: other import of "strings"` {
		t.Errorf("json: %+v", out)
	}
	put(t, map[string]string{"m.go": strings.Replace(code, "\t\"strings\"\n", "\t\"strings\" //golyze:ignore staticcheck/ST1019 kept\n", 1)})
	if code, stdout, stderr := run("run"); code != 0 {
		t.Errorf("suppressed: exit %d, %s%s", code, stdout, stderr)
	}
}

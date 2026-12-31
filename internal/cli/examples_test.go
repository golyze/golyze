package cli

import (
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/linters"
)

// Each example in internal/linters/examples has one finding of its rule in the
// code that is said to be reported, and nothing else. They run as in a
// repository without a configuration.
func TestExamplesOfRules(t *testing.T) {
	textFormat(t)
	t.Setenv("CGO_ENABLED", "1")
	files := map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n"}
	var want []string
	for _, l := range linters.All() {
		for _, c := range l.Checks {
			e := c.Example()
			if e == nil || e.Assembly && runtime.GOARCH != "amd64" {
				continue
			}
			dir := strings.ToLower(strings.ReplaceAll(c.ID(), "/", "_")) + "/"
			for name, text := range c.ExampleFiles() {
				files[dir+name] = text
			}
			want = append(want, dir+"bad "+c.ID())
		}
	}
	module(t, files)
	_, stdout, stderr := run("run", "--no-cache")
	var got []string
	for _, m := range regexp.MustCompile(`(?m)^([^/\s]+/\w+)/[^/\s]+:\d+:\d+: .*\((\S+)\)$`).FindAllStringSubmatch(stdout, -1) {
		got = append(got, m[1]+" "+m[2])
	}
	slices.Sort(got)
	slices.Sort(want)
	if len(want) < 2 || !slices.Equal(got, want) {
		t.Errorf("the findings differ from one for each bad example\ngot  %q\nwant %q\n%s%s", got, want, stdout, stderr)
	}
}

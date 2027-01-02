package escape

import (
	"os/exec"
	"strings"
	"testing"
)

// The program has to get each word as it was, and no path as an option.
func TestCommand(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip(err)
	}
	words := []string{"a/...", "a b", "it's", "$HOME", "-x", "--", "", "*", "a=b", "é", "a\nb", "\x1b[2J"}
	paths := make([]string, len(words))
	for i, w := range words {
		if paths[i] = w; strings.HasPrefix(w, "-") {
			paths[i] = "./" + w
		}
	}
	show := NewCommand("sh", "-c", `printf '%s|' "$X" "$@"`, "sh")
	set := Command{}.Set("X", "1 2")
	for name, tc := range map[string]struct {
		command Command
		want    []string
	}{
		"words":        {show.Words(words...), append([]string{""}, words...)},
		"paths":        {show.Paths(words...), append([]string{""}, paths...)},
		"quoted paths": {show.QuotedPaths(words...), append([]string{""}, paths...)},
		"flag":         {show.Flag("--config", "a b"), []string{"", "--config", "a b"}},
		"setting":      {set.With(show).With(Command{}.Paths("-x")), []string{"1 2", "./-x"}},
		"elsewhere":    {set.With(show).Words("a").In("/"), []string{"1 2", "a"}},
	} {
		out, err := exec.Command(sh, "-c", tc.command.Raw()).CombinedOutput()
		if want := strings.Join(tc.want, "|") + "|"; err != nil || string(out) != want {
			t.Errorf("%s: %v\n%s\ngives %q, want %q", name, err, tc.command, out, want)
		}
		if Needed(tc.command.String()) {
			t.Errorf("%s: %q is printed as it is", name, tc.command)
		}
	}
	if !(Command{}).IsZero() || show.IsZero() {
		t.Error("IsZero is wrong")
	}
}

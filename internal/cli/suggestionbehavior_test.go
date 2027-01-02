package cli

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// The fixes of these rules are suggestions. They may change behavior, but not by what
// an operator belongs to, or by a buffer that two values share.
func TestSuggestionsKeepBehavior(t *testing.T) {
	textFormat(t)
	module(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": `rules:
  govet/inline: error
  staticcheck/QF1005: error
  staticcheck/QF1006: error
  staticcheck/S1001: error
  staticcheck/S1030: error
`,
		"main.go": `package main

import (
	"bytes"
	"fmt"
	"math"
)

//go:fix inline
func sub(a, b int) int { return a - b }

//go:fix inline
func add(a, b int) int { return a + b }

//go:fix inline
func sum(a, b float64) float64 { return a + b }

//go:fix inline
func ratio(a, b int) int { return a / b }

func operators() {
	a, b, c := 10, 5, 3
	fmt.Println(a-sub(b, c), a-add(b, c), a+add(b, c), sub(b, c)-a, a/ratio(b, c), a*sub(b, c), ratio(a, sub(b, c)), -sub(b, c))
	x, y := 1e100, 1.0
	fmt.Println(-x+sum(x, y), sum(x, y))
	fmt.Println(x/math.Pow(y+1, 2), 2*math.Pow(y+1, 3), math.Pow(y+1, 2)/x, y-math.Pow(3, 2))
}

func loops() {
	rounds := 0
	for d := range map[float64]bool{math.NaN(): true} {
		for {
			if d < 0.01 || rounds == 3 {
				break
			}
			rounds++
		}
	}
	fmt.Println(rounds)
	for {
		if rounds < 1 {
			break
		}
		rounds--
	}
	fmt.Println(rounds)
}

func kept() {
	var buf bytes.Buffer
	buf.WriteString("first")
	saved := []byte(buf.String())
	buf.Reset()
	buf.WriteString("2nd")
	fmt.Println(string(saved), string(buf.Bytes()))
}

func rounds() {
	var all [][]byte
	var buf bytes.Buffer
	for _, s := range []string{"a", "b"} {
		buf.Reset()
		buf.WriteString(s)
		all = append(all, []byte(buf.String()))
	}
	fmt.Printf("%s\n", all)
}

func given(buf *bytes.Buffer) []byte { return []byte(buf.String()) }

func deferred(buf bytes.Buffer) []byte {
	local := &buf
	defer local.Reset()
	return []byte(local.String())
}

func handedOver() []string {
	var buf bytes.Buffer
	var all []string
	take := func(b []byte) { all = append(all, string(b)) }
	for _, s := range []string{"a", "b"} {
		buf.WriteString(s)
		take([]byte(buf.String()))
		buf.Reset()
	}
	return all
}

func copies() {
	buf := []byte("ab......")
	src, dst := buf[:6], buf[2:8]
	for i := range src {
		dst[i] = src[i]
	}
	apart := []byte("ab......")
	n := 2
	first, second := apart[:n], apart[n:]
	for i, b := range first {
		second[i] = b
	}
	down := []byte("abcdef")
	for i := 0; i < len(down[2:]); i++ {
		down[i] = down[2:][i]
	}
	other := make([]byte, len(down))
	for i := range down {
		other[i] = down[i]
	}
	fmt.Println(string(buf), string(apart), string(down), string(other))
}

func own() []byte {
	var buf bytes.Buffer
	fmt.Fprint(&buf, "own")
	return []byte(buf.String())
}

func ownPointer() []byte {
	buf := new(bytes.Buffer)
	fmt.Fprint(buf, "pointer")
	return []byte(buf.String())
}

func main() {
	operators()
	loops()
	kept()
	rounds()
	copies()
	fmt.Println(handedOver())
	shared := bytes.NewBufferString("given")
	got := given(shared)
	shared.Reset()
	shared.WriteString("x")
	fmt.Println(string(got), string(own()), string(ownPointer()), string(deferred(bytes.Buffer{})))
}
`,
	})
	output := func() string {
		out, err := exec.Command("go", "run", ".").CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return string(out)
	}
	before := output()
	_, stdout, _ := run("run", "--fix-suggestions")
	if after := output(); after != before {
		t.Errorf("the program prints\n%s\nand with the fixes\n%s", before, after)
	}
	data, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"a-(b-c), a-(b+c), a+b+c, b-c-a, a/(b/c), a*(b-c), a/(b-c), -(b - c)",
		"-x+(x+y), x+y",
		"x/((y+1)*(y+1)), 2*((y+1)*(y+1)*(y+1)), (y+1)*(y+1)/x, y-",
		"for !(d < 0.01 || rounds == 3) {",
		"for rounds >= 1 {",
		"saved := []byte(buf.String())",
		"fmt.Println(string(saved), buf.String())",
		"all = append(all, []byte(buf.String()))",
		"func given(buf *bytes.Buffer) []byte { return []byte(buf.String()) }",
		"return []byte(local.String())",
		"dst[i] = src[i]",
		"copy(second, first)",
		"copy(down, down[2:])",
		"copy(other, down)",
		"fmt.Fprint(&buf, \"own\")\n\treturn buf.Bytes()",
		"fmt.Fprint(buf, \"pointer\")\n\treturn buf.Bytes()",
	} {
		if !strings.Contains(string(data), want) {
			t.Errorf("the code has no %q", want)
		}
	}
	// A finding whose change would be wrong is not there, and one without a fix is.
	for _, c := range []struct {
		line string
		want bool
	}{
		{"saved := []byte(buf.String())", false},
		{"all = append(all, []byte(buf.String()))", false},
		{"return []byte(local.String())", false},
		{"for i := range src {", false},
		{"take([]byte(buf.String()))", true},
		{"func given(buf *bytes.Buffer)", true},
	} {
		before, _, _ := strings.Cut(string(data), c.line)
		at := fmt.Sprintf("main.go:%d:", strings.Count(before, "\n")+1)
		if got := strings.Contains(stdout, "\n"+at) || strings.HasPrefix(stdout, at); got != c.want {
			t.Errorf("there is a finding for %q: %v, want %v", c.line, got, c.want)
		}
	}
	if t.Failed() {
		t.Logf("%s\n%s", data, stdout)
	}
}

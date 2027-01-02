package cli

import (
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

//go:fix inline
func or(a, b int) int { return a | b }

//go:fix inline
func neg(a int) int { return -a }

//go:fix inline
func at(p *int) int { return *p }

//go:fix inline
func deref(p **int) *int { return *p }

//go:fix inline
func minus(a, b number) number { return a - b }

//go:fix inline
func join(a, b string) string { return a + b }

//go:fix inline
func next(c chan func() any) func() any { return <-c }

//go:fix inline
func take(c chan any) any { return <-c }

type number int

func (n number) twice() number { return n * 2 }

func places() {
	a, b, c := 64, 5, 3
	s, t, p := "ab", "cd", &b
	fmt.Println(^or(b, c), a<<sub(b, c), sub(b, c)<<1, a&^or(b, c), a == sub(b, c))
	fmt.Println(a-neg(b), a - neg(b), -neg(b), a/at(p), *deref(&p))
	fmt.Println(minus(5, 3).twice(), join(s, t)[1], join(s, t)[1:3])
	functions, values := make(chan func() any, 1), make(chan any, 1)
	functions <- func() any { return 9 }
	values <- 8
	fmt.Println(next(functions)(), take(values).(int))
}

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
	d := math.NaN()
	for {
		if (d < 0.02) {
			break
		}
		if rounds++; rounds == 3 {
			break
		}
	}
	fmt.Println(rounds)
	for {
		if (d < 0.03) || (d > 0.03) || rounds == 6 {
			break
		}
		rounds++
	}
	fmt.Println(rounds)
	for {
		if !(d >= 0.04) || rounds == 9 {
			break
		}
		rounds++
	}
	fmt.Println(rounds)
	for {
		if d < dist(point{1, 2}) || rounds == 12 {
			break
		}
		rounds++
	}
	fmt.Println(rounds)
	for {
		if d < func() float64 { return 0.05 }() || // a comment
			// another one
			d > dist(point{
				x: 3, // and one more
				y: 4,
			}) || rounds == 15 {
			break
		}
		rounds++
	}
	fmt.Println(rounds)
}

type point struct{ x, y float64 }

func dist(p point) float64 { return p.x + p.y }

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
	places()
	loops()
	kept()
	rounds()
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
		"for !(d < 0.02) {",
		"for !(d < 0.03) && !(d > 0.03) && rounds != 6 {",
		"for (d >= 0.04) && rounds != 9 {",
		"for !(d < dist(point{1, 2}) || rounds == 12) {",
		"for !(d < func() float64 { return 0.05 }() ||",
		"^(b | c), a<<(b-c), (b-c)<<1, a&^(b|c), a == b-c)",
		"a-(-b), a - -b, -(-b), a/(*p), **&p)",
		"(number(5) - number(3)).twice(), (s + t)[1], (s + t)[1:3])",
		"(<-functions)(), (<-values).(int))",
		"saved := []byte(buf.String())",
		"fmt.Println(string(saved), buf.String())",
		"all = append(all, []byte(buf.String()))",
		"func given(buf *bytes.Buffer) []byte { return []byte(buf.String()) }",
		"return []byte(local.String())",
		"fmt.Fprint(&buf, \"own\")\n\treturn buf.Bytes()",
		"fmt.Fprint(buf, \"pointer\")\n\treturn buf.Bytes()",
	} {
		// The condition in parentheses keeps the file from being formatted.
		if !strings.Contains(strings.ReplaceAll(string(data), " ", ""), strings.ReplaceAll(want, " ", "")) {
			t.Errorf("the code has no %q", want)
		}
	}
	if t.Failed() {
		t.Logf("%s\n%s", data, stdout)
	}
}

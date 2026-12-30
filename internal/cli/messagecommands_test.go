package cli

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"
)

var (
	// mention is golyze with the two words after it, where they can be the name
	// of a command. A file, a path or a comment such as .golyze.yaml,
	// golyze/typecheck or golyze:ignore is none.
	mention = regexp.MustCompile(`(?:^|[^\w./-])golyze[ \t]+([a-z][\w-]*)(?:[ \t]+([a-z][\w-]*))?`)

	// prose are the words that follow golyze where it is only the name of the
	// program. Between backticks it is a call, so none of them is excused there.
	prose = []string{
		"adds", "again", "and", "applies", "at", "builds", "built", "can",
		"cannot", "changed", "checked", "checks", "could", "did", "does",
		"finds", "fixes", "follows", "for", "from", "gives", "has", "holds",
		"honors", "imports", "in", "into", "is", "keeps", "knows", "leaves",
		"lints", "lists", "looks", "lost", "makes", "must", "names", "needs",
		"neither", "no", "noted", "notes", "on", "or", "outside", "overwrites",
		"ran", "reads", "recorded", "records", "removed", "reports", "runs",
		"skips", "so", "takes", "to", "up", "was", "where", "which", "with",
		"without", "writes", "wrote",
	}

	// phrases are texts in which a word that could be the name of a command is
	// none, so that the word is still checked everywhere else.
	phrases = []string{
		"golyze and fix what it reports",
		"golyze check less",
		"golyze check more",
		"golyze rules of this repository",
	}

	// argumentTakers have subcommands and take arguments too. They are listed
	// here so that their last subcommand, once removed, is not read as an
	// argument.
	argumentTakers = []string{"baseline"}

	// pathRest is what follows a word that starts a path or the name of a file.
	pathRest = regexp.MustCompile(`^(?:/|\.\w)`)
)

// wrongMentions returns where text names a command that golyze does not have,
// as the offsets of the word golyze and what follows it.
func wrongMentions(text string) [][2]int {
	var found [][2]int
	for at := 0; ; {
		m := mention.FindStringSubmatchIndex(text[at:])
		if m == nil {
			return found
		}
		for i := range m {
			if m[i] >= 0 {
				m[i] += at
			}
		}
		start := strings.LastIndex(text[:m[2]], "golyze")
		// The second word can be golyze again.
		at = m[3]
		words := []string{text[m[2]:m[3]]}
		if m[4] >= 0 && !pathRest.MatchString(text[m[5]:]) {
			words = append(words, text[m[4]:m[5]])
		}
		call := strings.Count(text[:start], "`")%2 == 1
		excused := func(word string) bool { return !call && slices.Contains(prose, word) }
		if slices.ContainsFunc(phrases, func(p string) bool { return strings.HasPrefix(text[start:], p) }) {
			continue
		}
		var isCommand bool
		isGroup := slices.Contains(argumentTakers, words[0])
		var subcommands []string
		for _, c := range commands {
			first, rest, _ := strings.Cut(c.name, " ")
			if first != words[0] {
				continue
			}
			if rest == "" {
				isCommand = true
			} else {
				isGroup, subcommands = true, append(subcommands, rest)
			}
		}
		end := m[3]
		switch {
		case !isCommand && !isGroup:
			if excused(words[0]) {
				continue
			}
		case !isGroup || len(words) == 1 && isCommand:
			continue
		case len(words) == 2:
			if slices.Contains(subcommands, words[1]) || excused(words[1]) {
				continue
			}
			end = m[5]
		default:
			// A group alone is no command, but its subcommand can be a
			// placeholder or a part of the text that is put together later.
			continue
		}
		found = append(found, [2]int{start, end})
	}
}

// part is a piece of a text and where the source has it.
type part struct {
	offset int
	at     token.Position
	raw    bool
}

// writtenText is a string of the source, or the content of a file.
type writtenText struct {
	text  string
	parts []part
}

// position returns where the source has the byte at offset of the text.
func (s writtenText) position(offset int) token.Position {
	p := s.parts[0]
	for _, next := range s.parts[1:] {
		if next.offset <= offset {
			p = next
		}
	}
	at := p.at
	// Only there does a line of the text stand for a line of the source.
	if p.raw {
		before := s.text[p.offset:offset]
		if n := strings.Count(before, "\n"); n > 0 {
			at.Line += n
			at.Column = len(before) - strings.LastIndex(before, "\n")
		}
	}
	return at
}

// stringsIn returns the strings of a Go file. What + puts together is one
// string, with %s for each part that is not written there.
func stringsIn(fset *token.FileSet, file *ast.File) []writtenText {
	var out []writtenText
	var join func(e ast.Expr, s *writtenText)
	join = func(e ast.Expr, s *writtenText) {
		switch e := e.(type) {
		case *ast.BinaryExpr:
			if e.Op == token.ADD {
				join(e.X, s)
				join(e.Y, s)
				return
			}
		case *ast.ParenExpr:
			join(e.X, s)
			return
		case *ast.BasicLit:
			if e.Kind == token.STRING {
				value, _ := strconv.Unquote(e.Value)
				s.parts = append(s.parts, part{len(s.text), fset.Position(e.Pos()), e.Value[0] == '`'})
				s.text += value
				return
			}
		}
		s.text += "%s"
	}
	var visit func(n ast.Node) bool
	visit = func(n ast.Node) bool {
		e, ok := n.(ast.Expr)
		if !ok {
			return true
		}
		switch e := e.(type) {
		case *ast.BinaryExpr:
			if e.Op != token.ADD {
				return true
			}
		case *ast.BasicLit:
		default:
			return true
		}
		var s writtenText
		join(e, &s)
		if len(s.parts) == 0 {
			return true
		}
		out = append(out, s)
		// The other operands can have strings of their own.
		var rest func(e ast.Expr)
		rest = func(e ast.Expr) {
			switch e := e.(type) {
			case *ast.BinaryExpr:
				if e.Op == token.ADD {
					rest(e.X)
					rest(e.Y)
					return
				}
			case *ast.ParenExpr:
				rest(e.X)
				return
			case *ast.BasicLit:
				return
			}
			ast.Inspect(e, visit)
		}
		rest(e)
		return false
	}
	ast.Inspect(file, visit)
	return out
}

// Every command that a message of golyze or a file that it writes names has to
// exist.
func TestMessagesNameCommands(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	// The packages that golyze links, so that a new one is checked too.
	pkgs, err := packages.Load(&packages.Config{
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedEmbedFiles | packages.NeedImports | packages.NeedDeps | packages.NeedModule,
		Dir:  root,
	}, "./cmd/golyze", "./golyzemain")
	if err != nil {
		t.Fatal(err)
	}
	var texts []writtenText
	fset := token.NewFileSet()
	read := 0
	packages.Visit(pkgs, nil, func(p *packages.Package) {
		for _, e := range p.Errors {
			t.Error(e)
		}
		if p.Module == nil || p.Module.Path != "github.com/golyze/golyze" {
			return
		}
		// The ignored files are those for other systems.
		for _, path := range slices.Concat(p.GoFiles, p.IgnoredFiles) {
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				continue
			}
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			texts = append(texts, stringsIn(fset, file)...)
			read++
		}
		for _, path := range p.EmbedFiles {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			texts = append(texts, writtenText{string(data), []part{{at: token.Position{Filename: path, Line: 1, Column: 1}, raw: true}}})
		}
	})
	if read == 0 {
		t.Fatal("read no source of golyze")
	}
	for _, s := range texts {
		for _, m := range wrongMentions(s.text) {
			at := s.position(m[0])
			if rel, err := filepath.Rel(root, at.Filename); err == nil {
				at.Filename = rel
			}
			lineStart := strings.LastIndex(s.text[:m[0]], "\n") + 1
			line, _, _ := strings.Cut(s.text[lineStart:], "\n")
			t.Errorf("%s: golyze has no command %q, which this text names: %q\nCorrect the name. If golyze is only the name of the program there, add the word after it to prose, or the text to phrases. To name a removed command on purpose, add the text from golyze on to phrases.",
				at, s.text[m[0]:m[1]], line)
		}
	}
}

func TestWrongMentions(t *testing.T) {
	for text, want := range map[string]string{
		"run golyze baseline update":                                               "",
		"golyze does not lint the standard library":                                "",
		"golyze baseline lists the recorded findings":                              "",
		"usage: golyze rule <command>":                                             "",
		"golyze rule %s and `golyze run --new`":                                    "",
		".golyze.yaml, golyze/typecheck, .golyze/x":                                "",
		"the golyze rules of this repository":                                      "",
		"golyze: there is no %q command; use `golyze rule list` to list the rules": "",
		"run golyze rules":                                                         "golyze rules",
		"golyze frobnicate, then":                                                  "golyze frobnicate",
		"start with `golyze rule lists`":                                           "golyze rule lists",
		"golyze baseline record":                                                   "golyze baseline record",
		"golyze baseline record.":                                                  "golyze baseline record",
		"golyze baseline internal/db or `golyze baseline x.go`":                    "",
		"golyze skill show golyze":                                                 "golyze skill show",
		"`golyze does` it":                                                         "golyze does",
		"```sh\ngolyze for\n```":                                                   "golyze for",
		"makes golyze check less, and":                                             "",
		"golyze and golyze frobnicate":                                             "golyze frobnicate",
	} {
		var got []string
		for _, m := range wrongMentions(text) {
			got = append(got, text[m[0]:m[1]])
		}
		if strings.Join(got, ", ") != want {
			t.Errorf("%q: got %q, want %q", text, got, want)
		}
	}
}

func TestStringsIn(t *testing.T) {
	const src = "package p\n\nvar a = \"golyze \" + \"one\"\n\nvar b = \"golyze \" + f(\"two\") + `\nx\ngolyze three`\n"
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "p.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range stringsIn(fset, file) {
		for _, m := range wrongMentions(s.text) {
			at := s.position(m[0])
			got = append(got, at.String()+" "+s.text[m[0]:m[1]])
		}
	}
	want := []string{"p.go:3:9 golyze one", "p.go:7:1 golyze three"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

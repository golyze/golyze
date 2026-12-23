package upstream

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// golangciCode is golangci-lint with the linters alpha and beta and the
// formatter fmtx.
var golangciCode = map[string]string{
	"pkg/config/linters_settings.go": `package config

import "runtime"

var defaultLintersSettings = LintersSettings{
	FormatterSettings: defaultFormatterSettings,
	Alpha: AlphaSettings{
		Max:   3,
		Tests: false,
		Procs: runtime.NumCPU(),
	},
}

type LintersSettings struct {
	FormatterSettings ` + "`mapstructure:\"-\"`" + `

	Alpha AlphaSettings ` + "`mapstructure:\"alpha\"`" + `

	Custom map[string]CustomLinterSettings ` + "`mapstructure:\"custom\"`" + `
}

type AlphaSettings struct {
	Max     int               ` + "`mapstructure:\"max\"`" + `
	Tests   bool              ` + "`mapstructure:\"tests\"`" + `
	Procs   int               ` + "`mapstructure:\"procs\"`" + `
	Go      string            ` + "`mapstructure:\"-\"`" + `
	Disable []string          ` + "`mapstructure:\"disable\"`" + `
	Rules   []AlphaRule       ` + "`mapstructure:\"rules\"`" + `
	Lists   map[string]*AlphaList ` + "`mapstructure:\"lists\"`" + `
}

type AlphaRule struct {
	AlphaBase ` + "`mapstructure:\",squash\"`" + `
	Severity  string ` + "`mapstructure:\"severity\"`" + `
}

type AlphaBase struct {
	Name string ` + "`mapstructure:\"name\"`" + `
}

type AlphaList struct {
	Allow []string ` + "`mapstructure:\"allow\"`" + `
}

type CustomLinterSettings struct {
	Path string ` + "`mapstructure:\"path\"`" + `
}

func (s *AlphaSettings) Validate() error { return nil }
`,
	"pkg/config/formatters_settings.go": `package config

var defaultFormatterSettings = FormatterSettings{Fmtx: FmtxSettings{Width: 80}}

type FormatterSettings struct {
	Fmtx FmtxSettings ` + "`mapstructure:\"fmtx\"`" + `
}

type FmtxSettings struct {
	Width int ` + "`mapstructure:\"width\"`" + `
}
`,
	golangciBuilder: `package lintersdb

func (LinterBuilder) Build(cfg *config.Config) ([]*linter.Config, error) {
	return []*linter.Config{
		linter.NewConfig(alpha.New(&cfg.Linters.Settings.Alpha)).
			WithGroups(config.GroupStandard).
			WithSince("v1.0.0").
			WithURL("https://example.com/alpha"),

		linter.NewConfig(beta.New()).
			WithSince("v1.0.0"),

		linter.NewConfig(fmtx.New(&cfg.Linters.Settings.Fmtx)).
			WithSince("v1.0.0"),

		linter.NewConfig(golinters.NewTypecheck()).
			WithInternal(),
	}, nil
}
`,
	"pkg/golinters/alpha/alpha.go": `package alpha

import "example.com/alpha"

func New(settings *config.AlphaSettings) *goanalysis.Linter {
	return goanalysis.NewLinterFromAnalyzer(alpha.Analyzer).WithConfig(map[string]any{
		"max":       settings.Max,
		"generated": true,
	})
}
`,
	"pkg/golinters/beta/beta.go":       "package beta\n\nfunc New() *goanalysis.Linter { return nil }\n",
	"pkg/golinters/fmtx/fmtx.go":       "package fmtx\n\nfunc New() *goanalysis.Linter { return nil }\n",
	"pkg/golinters/internal/util.go":   "package internal\n\nfunc FormatCode(code string) string { return code }\n",
	"pkg/goformatters/fmtx/fmtx.go":    "package fmtx\n",
	"pkg/result/processors/exclude.go": "package processors\n\nfunc exclude(path string) bool { return path == \"\" }\n",
	golangciSchema: `{
  "definitions": {"alpha-names": {"enum": ["one", "two"]}, "linter-names": {"enum": ["alpha", "beta"]}},
  "properties": {"linters": {"properties": {"settings": {"properties": {"alpha": {"properties": {
    "disable": {"items": {"$ref": "#/definitions/alpha-names"}},
    "rules": {"items": {"properties": {"severity": {"enum": ["error", "warning"]}, "name": {"$ref": "#/definitions/linter-names"}}}},
    "lists": {"patternProperties": {"^.+$": {"properties": {"allow": {"items": {"type": "string"}}}}}}
  }}}}}}}
}`,
}

// replaced returns golangciCode with the texts replaced, given as a file, what
// is there, and what comes in its place. A file with nothing to replace gets the
// new text.
func replaced(t *testing.T, code map[string]string, edits ...string) map[string]string {
	t.Helper()
	out := maps.Clone(code)
	for e := range slices.Chunk(edits, 3) {
		if e[1] == "" {
			out[e[0]] = e[2]
			continue
		}
		if !strings.Contains(out[e[0]], e[1]) {
			t.Fatalf("%s does not contain %q", e[0], e[1])
		}
		out[e[0]] = strings.Replace(out[e[0]], e[1], e[2], 1)
	}
	return out
}

func golangciRecords(version string) *Records {
	return &Records{
		GolangciLint:  Module{Module: "example.com/gl", Version: version},
		GolangciFiles: map[string]string{"pkg/result/processors/exclude.go": "Matches paths."},
		Linters: map[string]Linter{
			"alpha": {Modules: []string{"example.com/alpha"}},
			"beta":  {Modules: []string{"example.com/beta"}},
			"own":   {Own: "Golyze's."},
		},
	}
}

func TestReadGolangci(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, golangciCode)
	g, err := ReadGolangci(Source{Version: "v1.0.0", Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]GolangciLinter{
		"alpha": {Package: "pkg/golinters/alpha", Traits: []string{"WithGroups(config.GroupStandard)"}},
		"beta":  {Package: "pkg/golinters/beta"},
	}; !reflect.DeepEqual(g.Linters, want) {
		t.Errorf("got the linters %+v, want %+v", g.Linters, want)
	}
	if want := map[string]GolangciSetting{
		"alpha.max":              {Type: "int", Default: "3"},
		"alpha.tests":            {Type: "bool"},
		"alpha.procs":            {Type: "int", Default: "runtime.NumCPU()"},
		"alpha.disable":          {Type: "[]string", Values: []string{"one", "two"}},
		"alpha.rules":            {Type: "list"},
		"alpha.rules[].name":     {Type: "string"},
		"alpha.rules[].severity": {Type: "string", Values: []string{"error", "warning"}},
		"alpha.lists":            {Type: "map"},
		"alpha.lists.*.allow":    {Type: "[]string"},
	}; !reflect.DeepEqual(g.Settings, want) {
		t.Errorf("got the settings %+v, want %+v", g.Settings, want)
	}
}

func TestGolangciCheck(t *testing.T) {
	const (
		settings = "pkg/config/linters_settings.go"
		wrapper  = "pkg/golinters/alpha/alpha.go"
	)
	for _, tt := range []struct {
		name  string
		edits []string // of v1.1.0, see replaced
		// want are the changes, each as its item and a part of its text.
		want [][2]string
	}{
		{
			name: "nothing that counts",
			edits: []string{
				"go.sum", "", "example.com/alpha v1.1.0 h1:x=\n",
				wrapper, `"example.com/alpha"`, `alpha "example.com/alpha/v2"`,
				wrapper, "\treturn goanalysis", "\t// A comment.\n\n\treturn goanalysis",
				golangciBuilder, `alpha")`, `alpha").WithAutoFix()`,
				golangciBuilder, "(config.GroupStandard)", "(\n\t\t\t\tconfig.GroupStandard,\n\t\t\t)",
				"pkg/golinters/internal/util.go", "(code string)", "(\n\tcode string,\n)",
				settings, "Max     int               `mapstructure:\"max\"`", "Max int `mapstructure:\"max\"` // At most.",
				settings, "Path string", "Path, Type string",
				settings, "\t\tTests: false,\n", "",
				"pkg/config/formatters_settings.go", "Width: 80", "Width: 100",
				"pkg/golinters/fmtx/fmtx.go", "return nil", "return &goanalysis.Linter{}",
				"pkg/golinters/alpha/alpha_test.go", "", "package alpha\n\nvar tested = true\n",
				"pkg/lint/lintersdb/builder_plugin_go.go", "", "package lintersdb\n\nfunc (b *PluginGoBuilder) Build() {}\n",
			},
		},
		{
			name: "new linter",
			edits: []string{
				golangciBuilder, "linter.NewConfig(beta.New())", "linter.NewConfig(gamma.New(&cfg.Linters.Settings.GammaV2)).WithSince(\"v1.1.0\"),\n\t\tlinter.NewConfig(beta.New())",
				settings, "\tCustom map", "\tGammaV2 GammaSettings `mapstructure:\"gamma_v2\"`\n\tCustom map",
				settings, "type AlphaSettings struct", "type GammaSettings struct {\n\tDeep bool `mapstructure:\"deep\"`\n}\n\ntype AlphaSettings struct",
				"pkg/golinters/gamma/gamma.go", "", "package gamma\n\nfunc New() {}\n",
			},
			want: [][2]string{{"linter gamma_v2", "New linter. Its settings: `deep`"}},
		},
		{
			name:  "linter removed",
			edits: []string{golangciBuilder, "\t\tlinter.NewConfig(beta.New()).\n\t\t\tWithSince(\"v1.0.0\"),\n", ""},
			want:  [][2]string{{"linter beta", "Removed"}},
		},
		{
			name: "linter deprecated, and another off by default",
			edits: []string{
				golangciBuilder, "beta.New()).", `beta.New()).DeprecatedWarning("Use alpha.", "v1.1.0", nil).`,
				golangciBuilder, "\t\t\tWithGroups(config.GroupStandard).\n", "",
			},
			want: [][2]string{
				{"linter alpha", "No longer declared with `WithGroups(config.GroupStandard)`"},
				{"linter beta", "Now declared with `DeprecatedWarning(\"Use alpha.\", \"v1.1.0\", nil)`"},
			},
		},
		{
			name: "settings",
			edits: []string{
				settings, "Max:   3", "Max:   4",
				settings, "\tProcs   int  ", "\tProcs   string  ",
				settings, `mapstructure:"allow"`, `mapstructure:"allowed"`,
				settings, "\tName string", "\tKind string `mapstructure:\"kind\"`\n\tTree []Tree `mapstructure:\"tree\"`\n\tName string",
				settings, "type AlphaBase struct", "type Tree []Tree\n\ntype AlphaBase struct",
				golangciSchema, `"two"`, `"three"`,
			},
			want: [][2]string{
				{"setting alpha.disable", "Now accepts `three`, no longer accepts `two`"},
				{"setting alpha.lists.*.allow", "Removed. It was of type `[]string`"},
				{"setting alpha.lists.*.allowed", "New, of type `[]string`"},
				{"setting alpha.max", "The default went from `3` to `4`"},
				{"setting alpha.procs", "The type went from `int` to `string`"},
				{"setting alpha.rules[].kind", "New, of type `string`"},
				{"setting alpha.rules[].tree", "New, of type `[]Tree`"},
			},
		},
		{
			name: "settings in rare forms",
			edits: []string{
				// A type that is not exported and one that contains itself, squashed.
				settings, "\tMax     int ", "\tcommon `mapstructure:\",squash\"`\n\tMax     int ",
				settings, "type AlphaRule struct", "type common struct {\n\tDepth int `mapstructure:\"depth\"`\n\tNext *common `mapstructure:\"next\"`\n}\n\ntype AlphaRule struct",
				settings, "Max:   3", "Max:   defaultMax",
				"pkg/config/defaults.go", "", "package config\n\nconst defaultMax = base + 1\n\nconst base = 2\n",
				golangciSchema, `"items": {"type": "string"}`, `"additionalProperties": {"anyOf": [{"enum": ["x"]}, {"const": "y"}]}`,
			},
			want: [][2]string{
				{"setting alpha.depth", "New, of type `int`"},
				{"setting alpha.lists.*.allow", "Now accepts only `x`, `y`"},
				{"setting alpha.max", "The default went from `3` to `defaultMax (defaultMax = base + 1) (base = 2)`"},
				{"setting alpha.next", "New, of type `common`"},
			},
		},
		{
			name: "linters outside of the list",
			edits: []string{
				golangciBuilder, "\treturn []*linter.Config{", "\tif cfg.Fast {\n\t\treturn fast(cfg), nil\n\t}\n\treturn []*linter.Config{",
				"pkg/lint/lintersdb/builder_extra.go", "", "package lintersdb\n\nfunc (ExtraBuilder) Build() {}\n",
			},
			want: [][2]string{
				{"file pkg/lint/lintersdb/builder_extra.go", "New file, with `func (ExtraBuilder) Build`. It can have linters"},
				{"file " + golangciBuilder, "Changed: `func (LinterBuilder) Build`"},
			},
		},
		{
			name: "code",
			edits: []string{
				wrapper, `"generated": true`, `"generated": false`,
				settings, "error { return nil }", "error { return errors.New(\"x\") }",
				"pkg/golinters/internal/util.go", "return code", "return strings.TrimSpace(code)",
				"pkg/result/processors/exclude.go", "exclude(path string)", "skip(path string)",
				"pkg/golinters/beta/config.go", "", "package beta\n\nvar config = 1\n",
			},
			want: [][2]string{
				{"file " + wrapper, "Changed: `func New`"},
				{"file pkg/golinters/beta/config.go", "New file, with `var config`"},
				{"file pkg/golinters/internal/util.go", "Changed: `func FormatCode`"},
				{"file pkg/result/processors/exclude.go", "Changed: `func exclude`, `func skip`. golyze: Matches paths."},
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			useProxy(t, proxy{"example.com/gl": {"v1.0.0": golangciCode, "v1.1.0": replaced(t, golangciCode, tt.edits...)}})
			var s golangciState
			if err := (GolangciCheck{Records: golangciRecords("v1.0.0"), To: "v1.1.0"}).look(t.Context(), &s); err != nil {
				t.Fatal(err)
			}
			ok := len(s.Changes) == len(tt.want)
			for i := range min(len(s.Changes), len(tt.want)) {
				ok = ok && s.Changes[i].Item == tt.want[i][0] && strings.Contains(s.Changes[i].Text, tt.want[i][1])
			}
			if !ok {
				t.Errorf("got the changes %+v, want %v", s.Changes, tt.want)
			}
		})
	}

	t.Run("exceptions", func(t *testing.T) {
		second := replaced(t, golangciCode, settings, "Max:   3", "Max:   4", wrapper, `"generated": true`, `"generated": false`)
		third := replaced(t, second, settings, "Max:   4", "Max:   5")
		useProxy(t, proxy{"example.com/gl": {"v1.0.0": golangciCode, "v1.1.0": second, "v1.2.0": third}})
		items := func(to, pinned string, exceptions ...string) string {
			t.Helper()
			r := golangciRecords(pinned)
			r.GolangciExceptions = map[string]Exception{}
			for _, item := range exceptions {
				r.GolangciExceptions[item] = Exception{Version: "v1.1.0", Reason: "Not for golyze."}
			}
			var s golangciState
			if err := (GolangciCheck{Records: r, To: to}).look(t.Context(), &s); err != nil {
				t.Fatal(err)
			}
			var out []string
			for _, c := range s.Changes {
				out = append(out, c.Item+": "+c.Text)
			}
			return strings.Join(out, "\n")
		}
		const file = "file " + wrapper + ": Changed: `func New`"
		for _, tt := range []struct{ got, want string }{
			{items("v1.1.0", "v1.0.0"), "setting alpha.max: The default went from `3` to `4`\n" + file},
			{items("v1.1.0", "v1.0.0", "setting alpha.max"), file},
			{items("v1.1.0", "v1.0.0", "linter alpha"), ""},
			// Changed again after the version of the exception.
			{items("v1.2.0", "v1.0.0", "setting alpha.max"), "setting alpha.max: The default went from `4` to `5`\n" + file},
			{items("v1.2.0", "v1.0.0", "linter alpha"), "setting alpha.max: The default went from `4` to `5`"},
			// A pinned revision after the exception, and after the latest version.
			{items("v1.2.0", "v1.2.0", "setting alpha.max"), ""},
			{items("v1.0.0", "v1.1.0"), ""},
		} {
			if tt.got != tt.want {
				t.Errorf("got\n%s\nwant\n%s", tt.got, tt.want)
			}
		}
	})

	t.Run("exceptions of a file of two linters", func(t *testing.T) {
		const shared = "pkg/shared.go"
		first := replaced(t, golangciCode, shared, "", "package pkg\n\nvar a = 1\n")
		useProxy(t, proxy{"example.com/gl": {"v1.0.0": first, "v1.1.0": replaced(t, first, shared, "1", "2")}})
		for exceptions, want := range map[string]int{"linter alpha": 1, "linter beta": 1, "linter alpha, linter beta": 0} {
			r := golangciRecords("v1.0.0")
			r.GolangciExceptions = map[string]Exception{}
			for item := range strings.SplitSeq(exceptions, ", ") {
				r.GolangciExceptions[item] = Exception{Version: "v1.1.0", Reason: "Not for golyze."}
			}
			for _, name := range []string{"alpha", "beta"} {
				l := r.Linters[name]
				l.GolangciLint.Files = []string{shared}
				r.Linters[name] = l
			}
			var s golangciState
			if err := (GolangciCheck{Records: r, To: "v1.1.0"}).look(t.Context(), &s); err != nil || len(s.Changes) != want {
				t.Errorf("%s: got the changes %+v and the error %v, want %d", exceptions, s.Changes, err, want)
			}
		}
	})

	run := func(t *testing.T, versions map[string]map[string]string, build string) (issue, failed string) {
		t.Helper()
		useProxy(t, proxy{"example.com/gl": versions})
		k := GolangciCheck{Records: golangciRecords("v1.0.0"), To: "latest"}
		if build != "" {
			k.Build = filepath.Join(t.TempDir(), "build")
			if err := os.WriteFile(k.Build, []byte(build), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		report := k.Run()
		if err := report.Write(filepath.Join(t.TempDir(), "report.json")); err != nil {
			t.Fatal(err)
		}
		for _, i := range report.Issues {
			issue += i.Body
		}
		for _, f := range report.Failed {
			failed += f.Error
		}
		return issue, failed
	}
	t.Run("issue", func(t *testing.T) {
		// A name upstream cannot end the code block or the span that it is in.
		issue, failed := run(t, map[string]map[string]string{"v1.0.0": golangciCode, "v1.1.0": replaced(t, golangciCode,
			wrapper, `"generated": true`, "\"generated\": \"``` @someone\"",
		)}, "\n")
		for _, text := range []string{
			"### `alpha`\n\n- `file " + wrapper + "`: Changed: `func New`",
			"````diff\n@@ func New @@\n",
			"\n+\t\t\"generated\": \"``` @someone\",\n",
			"golangci-lint:\n  exceptions:\n    file " + wrapper + ":\n      version: v1.1.0\n",
			"also moves the pin, `rev` of golangci-lint in `bench/corpus.json`",
			"The latest release is `v1.1.0`, from 2026-12-22.",
		} {
			if !strings.Contains(issue, text) {
				t.Errorf("the issue does not contain %q:\n%s", text, issue)
			}
		}
		if failed != "" {
			t.Errorf("failed: %s", failed)
		}
	})
	t.Run("only the build is not checked", func(t *testing.T) {
		issue, failed := run(t, map[string]map[string]string{"v1.0.0": golangciCode, "v1.1.0": replaced(t, golangciCode, settings, "Max:   3", "Max:   4")}, "go build: exit 1: dial tcp: no route to host\n")
		if !strings.Contains(issue, "`setting alpha.max`") || !strings.Contains(issue, "**A part of the check failed**") || !strings.Contains(failed, "dial tcp") {
			t.Errorf("got the issue %q and the failure %q", issue, failed)
		}
	})
	t.Run("long issue", func(t *testing.T) {
		big := "package beta\n\n" + strings.Repeat("// x\nvar x = `"+strings.Repeat("x", 90)+"`\n", 200)
		files := []string{}
		for range 40 {
			files = append(files, "pkg/golinters/beta/"+strings.Repeat("b", len(files)/3+1)+".go", "", big)
		}
		issue, _ := run(t, map[string]map[string]string{"v1.0.0": golangciCode, "v1.1.0": replaced(t, golangciCode, files...)}, "")
		if len(issue) > 60000 || !strings.Contains(issue, "more changes are left out here") || !strings.Contains(issue, "## When it is done") {
			t.Errorf("got an issue of %d bytes without its end: %.3000s", len(issue), issue)
		}
	})
	t.Run("the pinned revision does not build", func(t *testing.T) {
		same := map[string]map[string]string{"v1.0.0": golangciCode}
		issue, failed := run(t, same, "go build: exit 1: pkg/golinters/alpha/alpha.go:7:2: undefined: alpha.Analyzer\n")
		if !strings.Contains(issue, "## The pinned revision no longer builds") || !strings.Contains(issue, "```text\ngo build: exit 1: pkg/golinters/alpha/alpha.go:7:2: undefined: alpha.Analyzer\n```") ||
			strings.Contains(issue, "exceptions:") || !strings.Contains(issue, "when the reviewed revision moves to one that builds. golangci-lint has none after the pinned one yet.") || failed != "" {
			t.Errorf("got the issue %q and the failure %q", issue, failed)
		}
		issue, failed = run(t, same, "go build: exit 1: pkg/golinters/alpha/alpha.go:3:8: example.com/alpha@v1.0.0: Get \"https://proxy.golang.org/x\": dial tcp: no route to host\n")
		if issue != "" || !strings.Contains(failed, "the build of the pinned golangci-lint: go build") {
			t.Errorf("got the issue %q and the failure %q", issue, failed)
		}
	})
	t.Run("the pinned revision does not build, and nothing is compared", func(t *testing.T) {
		issue, failed := run(t, nil, "go build: exit 1: pkg/golinters/alpha/alpha.go:7:2: undefined: timeout\n")
		if issue != "" || !strings.Contains(failed, "502 Bad Gateway") || strings.Contains(failed, "undefined: timeout") {
			t.Errorf("got the issue %q and the failure %q", issue, failed)
		}
	})
	t.Run("not checked", func(t *testing.T) {
		var deep string // 2^20 settings
		for i := range 20 {
			deep += fmt.Sprintf("type S%d struct{ A, B S%d }\n\n", i, i+1)
		}
		deep += "type S20 int\n\n"
		if issue, failed := run(t, nil, ""); issue != "" || !strings.Contains(failed, "502 Bad Gateway") {
			t.Errorf("got the issue %q and the failure %q", issue, failed)
		}
		for name, edits := range map[string][]string{
			"has no struct LintersSettings":      {settings, "type LintersSettings struct", "type Settings struct"},
			"it lists no linters":                {golangciBuilder, "", "package lintersdb\n"},
			"cannot tell which linter":           {golangciBuilder, "beta.New()", "newBeta"},
			"cannot tell which linter &linter":   {golangciBuilder, "\t\tlinter.NewConfig(beta", "\t\t&linter.Config{},\n\t\tlinter.NewConfig(beta"},
			"more settings than can be read":     {settings, "type AlphaBase struct {", deep + "type AlphaBase struct {\n\tDeep S0 `mapstructure:\"deep\"`"},
			"is not a literal":                   {settings, "AlphaSettings{\n\t\tMax:   3,\n\t\tTests: false,\n\t\tProcs: runtime.NumCPU(),\n\t}", "newAlpha()"},
			"two linters seem to be named alpha": {golangciBuilder, "beta.New()", "alpha.NewV2()"},
			"golangci.next.jsonschema.json":      {golangciSchema, "", "{"},
			"has no name of a setting":           {settings, "`mapstructure:\"max\"`", `"mapstructure:\"m\\n@someone\""`},
		} {
			issue, failed := run(t, map[string]map[string]string{"v1.0.0": golangciCode, "v1.1.0": replaced(t, golangciCode, edits...)}, "")
			if issue != "" || !strings.Contains(failed, name) {
				t.Errorf("%s: got the issue %q and the failure %q", name, issue, failed)
			}
		}
	})
}

func TestCheckGolangciItems(t *testing.T) {
	read := func(version string, edits ...string) *Golangci {
		t.Helper()
		dir := t.TempDir()
		writeFiles(t, dir, replaced(t, golangciCode, edits...))
		g, err := ReadGolangci(Source{Version: version, Dir: dir})
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	versions := map[string]*Golangci{
		"v1.0.0": read("v1.0.0"),
		"v1.1.0": read("v1.1.0", "pkg/config/linters_settings.go", `mapstructure:"allow"`, `mapstructure:"allowed"`),
	}
	const reason = "Not for golyze."
	for _, tt := range []struct {
		name       string
		exceptions map[string]Exception
		edit       func(r *Records)
		want       []string
	}{
		{
			name: "settings of the pinned and of a later version",
			exceptions: map[string]Exception{
				"setting alpha.max":             {"v1.0.0", reason},
				"setting alpha.lists.*.allow":   {"v1.1.0", reason},
				"setting alpha.lists.*.allowed": {"v1.1.0", reason},
				"file pkg/golinters/alpha/alpha.go": {
					"v1.1.0", reason,
				},
			},
		},
		{
			name: "wrong",
			exceptions: map[string]Exception{
				"alpha.max":                         {"v1.1.0", reason},
				"file pkg/golinters/alpha/alpha.go": {"v1.0.0", reason},
				"linter gamma":                      {"v1.1.0", reason},
				"setting alpha.lists.*.allowed":     {"v1.0.0", reason},
				"setting alpha.max":                 {"v1.1.0", ""},
				"setting alpha.tests":               {"", reason},
			},
			want: []string{
				"exceptions.alpha.max is not `linter <name>`",
				"alpha.go is about a change from before the pinned version: remove it",
				"golangci-lint has no linter gamma at the pinned version",
				"golangci-lint has no setting alpha.lists.*.allowed at the pinned version",
				"exceptions.setting alpha.max has no reason",
				"exceptions.setting alpha.tests has no version that can be read",
			},
		},
		{
			name: "linter that golangci-lint does not have",
			edit: func(r *Records) { r.Linters["gamma"] = Linter{Modules: []string{"example.com/gamma"}} },
			want: []string{"golangci-lint v1.0.0 has no linter gamma"},
		},
		{
			name:       "linter that golyze keeps",
			edit:       func(r *Records) { r.Linters["gamma"] = Linter{Modules: []string{"example.com/gamma"}} },
			exceptions: map[string]Exception{"linter gamma": {"v1.0.0", "People use it."}},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := golangciRecords("v1.0.0")
			r.GolangciExceptions = tt.exceptions
			if tt.edit != nil {
				tt.edit(r)
			}
			want(t, r.CheckGolangciItems(versions), tt.want...)
		})
	}
}

func TestDiffText(t *testing.T) {
	lines := func(s ...string) string { return strings.Join(s, "\n") }
	for _, tt := range []struct{ name, a, b, want string }{
		{"same but for the layout", lines("a", "\tb"), lines("a", "", "b"), ""},
		{"changed line", lines("1", "2", "3", "4", "5", "6"), lines("1", "2", "3", "x", "5", "6"), " 2\n 3\n-4\n+x\n 5\n 6\n"},
		{"two places", lines("a", "1", "2", "3", "4", "5", "b"), lines("x", "1", "2", "3", "4", "5", "y"), "-a\n+x\n 1\n 2\n...\n 4\n 5\n-b\n+y\n"},
		{"new", "", lines("a", "b"), "+a\n+b\n"},
		{"gone", lines("a", "b"), "", "-a\n-b\n"},
	} {
		if got := diffText(tt.a, tt.b); got != tt.want {
			t.Errorf("%s: got\n%s\nwant\n%s", tt.name, got, tt.want)
		}
	}
	long := strings.Repeat("x\n", 3000)
	if got := diffText(long, long+"y"); strings.Count(got, "\n") != 6001 {
		t.Errorf("a long text gives %d lines", strings.Count(got, "\n"))
	}
}

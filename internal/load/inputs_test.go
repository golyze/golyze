package load

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/golyze/golyze/internal/pathname"
)

func TestReadModuleInputs(t *testing.T) {
	root := t.TempDir()
	at := func(names ...string) []string {
		var out []string
		for _, name := range names {
			out = append(out, filepath.Join(root, filepath.FromSlash(name)))
		}
		return out
	}
	for name, content := range map[string]string{
		"w/m/go.mod":     "module example.com/m\n\ngo 1.27\n\nreplace (\n\texample.com/a => ../a\n\texample.com/a v1.0.0 => ../a\n\texample.com/b => example.com/c v1.0.0\n)\n",
		"w/m/other.mod":  "module example.com/m\n\ngo 1.27\n\nreplace example.com/other => ./other\n",
		"w/m/sub/sub.go": "package sub\n",
		"w/n/go.mod":     "module example.com/n\n\ngo 1.27\n",
		"w/go.work":      "go 1.27\n\nuse (\n\t./m\n\t./n\n)\n\nreplace example.com/d => ../d\n",
		"w/n/over.json":  `{"Replace": {"n.go": "", "other.mod": "../text"}}`,
	} {
		path := at(name)[0]
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mod := func(path, dir string, main bool) LocalModule {
		m := LocalModule{Path: path, Dir: at(dir)[0], Main: main}
		if main {
			m.GoVersion = "1.27"
		}
		return m
	}
	for _, tc := range []struct {
		name         string
		dir          string
		environ, env map[string]string
		modules      []LocalModule
		files        []string
		absent       []string // of those below root
	}{
		{
			name: "one module, from a directory in it", dir: "w/m/sub",
			env:     map[string]string{"GOMOD": "w/m/go.mod"},
			modules: []LocalModule{mod("example.com/m", "w/m", true), mod("example.com/a", "w/a", false)},
			files:   at("w/m/go.mod", "w/m/go.sum", "w/m/vendor/modules.txt", "w/a/go.mod"),
			absent:  at("w/m/sub/go.mod", "w/m/sub/go.work", "w/m/go.work", "w/go.work", "go.work", "w/m/vendor"),
		},
		{
			name: "workspace", dir: "w/m",
			env:     map[string]string{"GOMOD": "w/m/go.mod", "GOWORK": "w/go.work"},
			modules: []LocalModule{mod("example.com/d", "d", false), mod("example.com/m", "w/m", true), mod("example.com/a", "w/a", false), mod("example.com/n", "w/n", true)},
			files: at("w/go.work", "w/go.work.sum", "w/vendor/modules.txt", "d/go.mod", "w/m/go.mod", "w/m/go.sum", "w/m/vendor/modules.txt",
				"w/a/go.mod", "w/n/go.mod", "w/n/go.sum", "w/n/vendor/modules.txt"),
			absent: at("w/m/go.work", "w/vendor", "w/m/vendor", "w/n/vendor"),
		},
		{
			name: "GOWORK=off and -modfile", dir: "w/m",
			environ: map[string]string{"GOWORK": "off"},
			env:     map[string]string{"GOMOD": "w/m/go.mod", "GOWORK": "off", "GOFLAGS": "-mod=mod -modfile=other.mod"},
			modules: []LocalModule{mod("example.com/m", "w/m", true), mod("example.com/other", "w/m/other", false)},
			files:   at("w/m/go.mod", "w/m/go.sum", "w/m/vendor/modules.txt", "w/m/other.mod", "w/m/other.sum", "w/m/other/go.mod"),
			absent:  at("w/m/vendor"),
		},
		{
			name: "-overlay", dir: "w/n",
			environ: map[string]string{"GOWORK": "off"},
			env:     map[string]string{"GOMOD": "w/n/go.mod", "GOWORK": "off", "GOFLAGS": "-overlay=over.json"},
			modules: []LocalModule{mod("example.com/n", "w/n", true)},
			files:   at("w/n/over.json", "w/text", "w/n/go.mod", "w/n/go.sum", "w/n/vendor/modules.txt"),
			absent:  at("w/n/vendor"),
		},
		{
			name: "no module", dir: "w",
			environ: map[string]string{"GOWORK": "off"},
			env:     map[string]string{"GOMOD": os.DevNull, "GOWORK": "off"},
			absent:  at("w/go.mod", "go.mod"),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GOWORK", tc.environ["GOWORK"])
			env := map[string]string{}
			for k, v := range tc.env {
				if (k == "GOMOD" || k == "GOWORK") && v != "off" && v != os.DevNull {
					v = at(v)[0]
				}
				env[k] = v
			}
			in := ReadModuleInputs(Options{Dir: at(tc.dir)[0]}, env)
			if !slices.Equal(in.Modules, tc.modules) {
				t.Errorf("modules:\n%v, want\n%v", in.Modules, tc.modules)
			}
			if !slices.Equal(in.Files, tc.files) {
				t.Errorf("files:\n%q, want\n%q", in.Files, tc.files)
			}
			// Those above root depend on where the test runs.
			var absent []string
			for _, path := range in.Absent {
				if pathname.Within(root, path) {
					absent = append(absent, path)
				}
			}
			slices.Sort(absent)
			slices.Sort(tc.absent)
			if !slices.Equal(absent, tc.absent) {
				t.Errorf("absent:\n%q, want\n%q", absent, tc.absent)
			}
		})
	}
}

func TestSplitGoFlags(t *testing.T) {
	for _, tc := range []struct {
		flags string
		want  []string
	}{
		{"", nil},
		{" -mod=mod\t-modfile=a.mod ", []string{"-mod=mod", "-modfile=a.mod"}},
		{"'-modfile=/a b/o.mod' -trimpath", []string{"-modfile=/a b/o.mod", "-trimpath"}},
		{"\"-modfile=/it's/o.mod\"-trimpath", []string{"-modfile=/it's/o.mod", "-trimpath"}},
		{"-modfile='a b'", []string{"-modfile='a", "b'"}},
	} {
		if got := SplitGoFlags(tc.flags); !slices.Equal(got, tc.want) {
			t.Errorf("%q: %q, want %q", tc.flags, got, tc.want)
		}
	}
}

func TestBuildTags(t *testing.T) {
	for _, tc := range []struct {
		configured []string
		goflags    string
		want       []string
	}{
		{},
		{configured: []string{"a"}, goflags: "-tags=b", want: []string{"a"}},
		{goflags: "-mod=mod -tags=a,,b", want: []string{"a", "b"}},
		{goflags: "--tags=a", want: []string{"a"}},
		{goflags: `"-tags=a b"`, want: []string{"a", "b"}},
		{goflags: "-tags='a'", want: []string{"a"}},
		{goflags: "-tags='a,b'", want: []string{"a,b"}},
		{goflags: "-tags=a -tags=b", want: []string{"b"}},
		{goflags: "-tags=a -tags="},
	} {
		if got := buildTags(tc.configured, tc.goflags); !slices.Equal(got, tc.want) {
			t.Errorf("buildTags(%q, %q) = %q, want %q", tc.configured, tc.goflags, got, tc.want)
		}
	}
}

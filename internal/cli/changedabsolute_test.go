package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An absolute path in go.mod or go.work leads to the code as it is now, which
// is not what the code before the change was built with.
func TestRunNewWithAbsolutePathsIntoTheRepository(t *testing.T) {
	const (
		module   = "module example.com/m\n\ngo 1.27\n"
		require  = module + "\nrequire example.com/dep v0.0.0\n"
		dep      = "module example.com/dep\n\ngo 1.27\n"
		callsDep = "package app\n\nimport \"example.com/dep\"\n\nfunc G() {\n\tdep.F()\n}\n\nvar _ = G\n"
		fails    = "package dep\n\n// Deprecated: gone.\nfunc F() {}\n"
		added    = "app/g.go:6:2: SA1019: example.com/dep.F is deprecated: gone. (staticcheck/SA1019)\n"
	)
	// The files of each case, for a path to the top of the repository.
	for _, tc := range []struct {
		name, goflags string
		files         func(top string) map[string]string
	}{
		{"replace", "", func(top string) map[string]string {
			return map[string]string{"go.mod": require + "\nreplace example.com/dep => " + top + "/dep\n"}
		}},
		{"replace in go.work", "", func(top string) map[string]string {
			return map[string]string{"go.mod": require, "go.work": "go 1.27\n\nuse " + top + "\n\nreplace example.com/dep => " + top + "/dep\n"}
		}},
		{"use", "", func(top string) map[string]string {
			return map[string]string{"go.mod": require, "go.work": "go 1.27\n\nuse (\n\t.\n\t" + top + "/dep\n)\n"}
		}},
		{"replace in a module outside the repository", "", func(top string) map[string]string {
			return map[string]string{
				"go.mod": require, "go.work": "go 1.27\n\nuse (\n\t.\n\t" + filepath.Dir(top) + "/lib\n)\n",
				"../lib/go.mod": "module example.com/lib\n\ngo 1.27\n\nrequire example.com/dep v0.0.0\n\nreplace example.com/dep => " + top + "/dep\n",
				"../lib/l.go":   "package lib\n",
			}
		}},
		{"replace of a version in two modules", "", func(top string) map[string]string {
			replace := "\nreplace example.com/dep v0.0.0 => " + top + "/dep\n"
			return map[string]string{
				"go.mod": require + replace, "go.work": "go 1.27\n\nuse (\n\t.\n\t./a/b\n)\n",
				"a/b/go.mod": "module example.com/b\n\ngo 1.27\n\nrequire example.com/dep v0.0.0\n" + replace, "a/b/b.go": "package b\n",
			}
		}},
		{"-modfile", "-modfile=local.mod", func(top string) map[string]string {
			return map[string]string{"go.mod": require, "local.mod": require + "\nreplace example.com/dep => " + top + "/dep\n"}
		}},
		{"ignored -modfile", "-modfile=x.gen.go.mod", func(top string) map[string]string {
			return map[string]string{".gitignore": "*.gen.go*\n", "go.mod": require, "x.gen.go.mod": require + "\nreplace example.com/dep => " + top + "/dep\n"}
		}},
		{"vendor", "", func(top string) map[string]string {
			return map[string]string{
				"go.mod":                      require + "\nreplace example.com/dep => " + top + "/dep\n",
				"vendor/modules.txt":          "# example.com/dep v0.0.0 => " + top + "/dep\n## explicit; go 1.27\nexample.com/dep\n# example.com/dep => " + top + "/dep\n",
				"vendor/example.com/dep/d.go": "package dep\n\nfunc F() {}\n",
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changedRepo(t)
			git(t, "rm", "-qrf", "app", "lib")
			if err := os.RemoveAll("app"); err != nil {
				t.Fatal(err)
			}
			top := filepath.ToSlash(workingDir(t))
			put(t, map[string]string{
				".golyze.yaml": callerRules, "app/g.go": callsDep,
				"dep/go.mod": dep, "dep/d.go": "package dep\n\nfunc F() {}\n",
			})
			put(t, tc.files(top))
			commitAll(t)
			t.Setenv("GOFLAGS", tc.goflags)
			changed := "dep/d.go"
			if tc.name == "vendor" {
				changed = "vendor/example.com/dep/d.go"
			}
			put(t, map[string]string{changed: fails})
			// The second run finds the copy as the first one left it.
			for range 2 {
				wantSinceHead(t, 1, added+unedited("", "app/g.go:6")+"1 new since HEAD (0 existing not shown)\n")
			}
		})
	}
	t.Run("an old finding", func(t *testing.T) {
		changedRepo(t)
		top := filepath.ToSlash(workingDir(t))
		put(t, map[string]string{".golyze.yaml": callerRules, "go.work": "go 1.27\n\nuse " + top + "\n", "app/bad.go": "package app\n\nimport \"errors\"\n\nfunc F() { errors.New(\"x\") }\n"})
		commitAll(t)
		put(t, map[string]string{"app/bad.go": "package app\n\nimport \"errors\"\n\n// F has a comment now.\nfunc F() { errors.New(\"x\") }\n"})
		wantSinceHead(t, 0, "0 new since HEAD (2 existing not shown)\n")
	})
	t.Run("replaces with a directory outside the repository", func(t *testing.T) {
		changedRepo(t)
		git(t, "rm", "-qrf", "app", "lib")
		outside := filepath.ToSlash(filepath.Dir(workingDir(t)))
		mod := func(name string) string {
			return "module example.com/" + name + "\n\ngo 1.27\n\nrequire example.com/dep v0.0.0\n\nreplace example.com/dep v0.0.0 => " + outside + "/dep\n"
		}
		// Only this one names the directory of the version that go selects.
		newer := strings.Replace(mod("c"), "dep v0.0.0\n", "dep v0.1.0\n", 1) + "\nreplace example.com/dep v0.1.0 => " + outside + "/newer\n"
		put(t, map[string]string{
			".golyze.yaml": callerRules, "go.work": "go 1.27\n\nuse (\n\t.\n\t./a/b\n\t../c\n)\n",
			"go.mod": mod("m"), "a/b/go.mod": mod("b"), "../c/go.mod": newer, "a/b/b.go": "package b\n", "../c/c.go": "package c\n",
			"../dep/go.mod": dep, "../dep/d.go": "package dep\n",
			"../newer/go.mod": dep, "../newer/d.go": fails, "app/g.go": callsDep,
		})
		commitAll(t)
		put(t, map[string]string{"app/g.go": callsDep + "\n// A comment.\n"})
		wantSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n")
	})
	// The go.mod of a module outside the repository keeps its absolute path.
	for _, tc := range []struct{ name, version, deep, uses, vendor, gowork string }{
		{name: "a module that the workspace uses", uses: "\t../dep\n"},
		{name: "vendor of a workspace", deep: " v0.1.0", vendor: "## workspace\n# example.com/dep v0.1.0 => DEP\n## explicit; go 1.27\nexample.com/dep\n# example.com/dep => DEP\n"},
		{name: "vendor of a workspace that uses the module", uses: "\t../dep\n", vendor: "## workspace\n# example.com/dep v0.1.0 => DEP\n## explicit; go 1.27\n"},
		// The words of ../c do not count here.
		{name: "vendor of a module", version: " v0.1.0", deep: " v0.2.0", vendor: "# example.com/dep v0.1.0 => DEP\n## explicit; go 1.27\nexample.com/dep\n", gowork: "off"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changedRepo(t)
			git(t, "rm", "-qrf", "app", "lib")
			to := filepath.ToSlash(filepath.Dir(workingDir(t))) + "/dep"
			mod := func(name, version string) string {
				return "module example.com/" + name + "\n\ngo 1.27\n\nrequire example.com/dep v0.1.0\n\nreplace example.com/dep" + version + " => " + to + "\n"
			}
			put(t, map[string]string{
				".golyze.yaml": callerRules, "go.work": "go 1.27\n\nuse (\n\t.\n\t./a/b\n\t../c\n" + tc.uses + ")\n",
				"go.mod": mod("m", tc.version), "a/b/go.mod": mod("b", tc.deep), "../c/go.mod": mod("c", ""), "a/b/b.go": "package b\n", "../c/c.go": "package c\n",
				"../dep/go.mod": dep, "../dep/d.go": fails, "app/g.go": callsDep,
			})
			if tc.vendor != "" {
				put(t, map[string]string{"vendor/modules.txt": strings.ReplaceAll(tc.vendor, "DEP", to)})
			}
			if tc.vendor != "" && tc.uses == "" {
				put(t, map[string]string{"vendor/example.com/dep/d.go": fails})
			}
			commitAll(t)
			t.Setenv("GOWORK", tc.gowork)
			put(t, map[string]string{"app/g.go": callsDep + "\n// A comment.\n"})
			// The second run finds the copy as the first one left it.
			for range 2 {
				wantSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n")
			}
		})
	}
	// Only without a workspace does go compare the path as the go.mod has it.
	t.Run("vendor of a module with and without a workspace", func(t *testing.T) {
		changedRepo(t)
		git(t, "rm", "-qrf", "app", "lib")
		put(t, map[string]string{
			".golyze.yaml": callerRules, "go.work": "go 1.27\n\nuse .\n", "go.mod": require + "\nreplace example.com/dep => ./dep/\n",
			"dep/go.mod": dep, "dep/d.go": fails, "app/g.go": callsDep, "vendor/example.com/dep/d.go": fails,
			"vendor/modules.txt": "# example.com/dep v0.0.0 => ./dep/\n## explicit; go 1.27\nexample.com/dep\n# example.com/dep => ./dep/\n",
		})
		commitAll(t)
		put(t, map[string]string{"app/g.go": callsDep + "\n// A comment.\n"})
		for _, gowork := range []string{"", "off", "", "off"} {
			t.Setenv("GOWORK", gowork)
			wantSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n")
		}
	})
	t.Run("vendor of a workspace around the repository", func(t *testing.T) {
		changedRepo(t)
		top := filepath.ToSlash(workingDir(t))
		put(t, map[string]string{
			".golyze.yaml": callerRules, "../go.work": "go 1.27\n\nuse (\n\t.\n\t" + top + "\n)\n", "../go.mod": "module example.com/top\n\ngo 1.27\n",
			"../vendor/modules.txt": "## workspace\n# example.com/dep => " + top + "/dep\n",
		})
		commitAll(t)
		t.Setenv("GOFLAGS", "-mod=readonly")
		put(t, map[string]string{"app/g.go": "package app\n"})
		// golyze cannot write there, and the go command does not read it.
		wantSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n")
	})
	// The code before the change needs a generated file of a module that the
	// current code no longer imports.
	t.Run("a module that is no longer imported", func(t *testing.T) {
		changedRepo(t)
		top := filepath.ToSlash(workingDir(t))
		put(t, map[string]string{
			".golyze.yaml": callerRules, "go.mod": require + "\nreplace example.com/dep => " + top + "/dep\n",
			"dep/go.mod": dep, "dep/d.go": "package dep\n", "dep/f.gen.go": "package dep\n\nfunc F() {}\n",
			"app/g.go": "package app\n\nimport (\n\t\"errors\"\n\n\t\"example.com/dep\"\n)\n\nfunc G() {\n\tdep.F()\n\terrors.New(\"x\")\n}\n",
		})
		commitAll(t)
		put(t, map[string]string{"app/g.go": "package app\n\nimport \"errors\"\n\nfunc G() { errors.New(\"x\") }\n"})
		wantSinceHead(t, 0, "0 new since HEAD (2 existing not shown)\n")
	})
}

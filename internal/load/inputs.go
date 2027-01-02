package load

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/golyze/golyze/internal/gocmd"
	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
)

// SkippedDir reports whether go leaves directories of this name, with all in
// them, out of a pattern such as ./..., unless the pattern starts in one.
func SkippedDir(name string) bool {
	return name == "vendor" || name == "testdata" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")
}

// LocalModule is a module whose files can change: a main module, or one that a
// replace directive takes from a directory.
type LocalModule struct {
	Path, Dir string
	Main      bool
	GoVersion string // the go line of a main module, or ""
}

// ModuleInputs is what the go command finds the modules of a run by.
type ModuleInputs struct {
	// Dir is the directory that go runs in, as go names it.
	Dir     string
	Modules []LocalModule
	// Required are those of the require directives of the main modules.
	Required []module.Version
	// Replaced are the replace directives, those of go.work first, which win, and the ones
	// with a version before the others of a file.
	Replaced []Replacement
	// Files are those whose text go reads. Some may not exist.
	Files []string
	// Absent are the paths where go looked for a go.work or go.mod, or for a
	// vendor directory, before it took the ones in use, or none.
	Absent []string
}

// Replacement is a replace directive. New has no version when it is a directory.
type Replacement struct{ Old, New module.Version }

// ReadModuleInputs reads them for a listing made with o, whose go env is env.
// What it cannot read is left out: the go command has reported it.
func ReadModuleInputs(o Options, env map[string]string) ModuleInputs {
	var in ModuleInputs
	in.Dir, _ = goCwd(o)
	gomod, gowork := env["GOMOD"], env["GOWORK"]
	if gomod == os.DevNull {
		gomod = ""
	}
	in.above("go.mod", gomod)
	if envLookup(o)("GOWORK") == "" {
		in.above("go.work", gowork)
	}
	alternative := ""
	for _, f := range SplitGoFlags(env["GOFLAGS"]) {
		name, value, _ := strings.Cut(f, "=")
		if strings.TrimLeft(name, "-") == "modfile" && value != "" {
			if alternative = value; !filepath.IsAbs(value) {
				alternative = filepath.Join(in.Dir, value)
			}
		}
	}
	in.Files = append(in.Files, overlayIn(in.Dir, env["GOFLAGS"]).files()...)
	// By go.work's directives, which win over those of the modules.
	replaced := map[string]bool{}
	if gowork == "" || gowork == "off" {
		if gomod != "" {
			in.main(filepath.Dir(gomod), alternative, replaced)
		}
		return in
	}
	root := filepath.Dir(gowork)
	in.Files = append(in.Files, gowork, gowork+".sum")
	in.vendor(root)
	data, err := os.ReadFile(gowork)
	if err != nil {
		return in
	}
	f, err := modfile.ParseWork(gowork, data, nil)
	if err != nil {
		return in
	}
	in.replace(root, f.Replace, replaced)
	for _, use := range f.Use {
		dir := use.Path
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(root, dir)
		}
		in.main(filepath.Clean(dir), "", replaced)
	}
	return in
}

// SplitGoFlags splits GOFLAGS as the go command does: a flag that contains
// spaces is in quotes as a whole, and nothing escapes a quote in it.
func SplitGoFlags(s string) []string {
	const space = " \t\n\r"
	var out []string
	for {
		if s = strings.TrimLeft(s, space); s == "" {
			return out
		}
		var flag string
		if quote := s[:1]; quote == "'" || quote == "\"" {
			var closed bool
			if flag, s, closed = strings.Cut(s[1:], quote); !closed {
				return out // go refuses it
			}
		} else if end := strings.IndexAny(s, space); end >= 0 {
			flag, s = s[:end], s[end:]
		} else {
			flag, s = s, ""
		}
		out = append(out, flag)
	}
}

// GoFlagsSetTags reports whether GOFLAGS, of the environment or of go env -w,
// has -tags.
func GoFlagsSetTags() bool {
	return slices.ContainsFunc(SplitGoFlags(goFlags()), func(f string) bool {
		_, ok := tagsFlag(f)
		return ok
	})
}

// asked keeps the last answer of go env, and the settings file it was for. A
// run asks for each configuration with builds, and each start of go costs.
var asked struct {
	sync.Mutex
	from, flags string
}

// goFlags returns GOFLAGS as go has it.
func goFlags() string {
	if flags := os.Getenv("GOFLAGS"); flags != "" {
		return flags
	}
	// The file of go env -w, by which a golyze that stays running sees a change.
	file, data := gocmd.EnvFile("")
	from := file + "\x00" + string(data)
	asked.Lock()
	defer asked.Unlock()
	if asked.from != from {
		// A failure is not kept. go most likely fails the listing as well.
		out, err := gocmd.In{}.Output(context.Background(), "env", "GOFLAGS")
		if err != nil {
			return ""
		}
		asked.from, asked.flags = from, strings.TrimSpace(string(out))
	}
	return asked.flags
}

// UserSettings returns what a go command in dir takes from the user beside its
// environment: the text of the go env -w file, and the GOPATH that comes from
// the home directory, or "" when GOPATH is set. The module cache is in it by
// default.
func UserSettings(dir string) (env, gopath string) {
	_, data := gocmd.EnvFile(dir)
	if os.Getenv("GOPATH") != "" {
		return string(data), ""
	}
	set := ""
	for line := range strings.Lines(string(data)) {
		// go takes the last line of a name, and an empty value sets nothing.
		if value, ok := strings.CutPrefix(line, "GOPATH="); ok {
			set = strings.TrimSuffix(value, "\n")
		}
	}
	if set != "" {
		return string(data), ""
	}
	if home, err := os.UserHomeDir(); err == nil {
		gopath = filepath.Join(home, "go")
	}
	return string(data), gopath
}

func tagsFlag(f string) (value string, ok bool) {
	name, value, _ := strings.Cut(f, "=")
	return value, strings.TrimLeft(name, "-") == "tags"
}

// buildTags returns the tags of a build: those of the configuration, or else
// those of GOFLAGS, which go reads when its command line has no -tags.
func buildTags(configured []string, goflags string) []string {
	if len(configured) > 0 {
		return configured
	}
	var tags []string
	for _, f := range SplitGoFlags(goflags) {
		if value, ok := tagsFlag(f); ok {
			// As go does: a list with a space or a quote is not split at commas.
			separators := ","
			if strings.ContainsAny(value, " '") {
				separators = " '"
			}
			tags = strings.FieldsFunc(value, func(r rune) bool { return strings.ContainsRune(separators, r) })
		}
	}
	return tags
}

// above notes the directories from Dir upwards that go looks for a file in
// before the one that has it, which is found, or "".
func (in *ModuleInputs) above(name, found string) {
	for dir := in.Dir; dir != ""; dir = filepath.Dir(dir) {
		path := filepath.Join(dir, name)
		if path == found {
			return
		}
		in.Absent = append(in.Absent, path)
		if filepath.Dir(dir) == dir {
			return
		}
	}
}

func (in *ModuleInputs) vendor(root string) {
	in.Files = append(in.Files, filepath.Join(root, "vendor", "modules.txt"))
	if dir := filepath.Join(root, "vendor"); !isDir(dir) {
		in.Absent = append(in.Absent, dir)
	}
}

// main adds the main module in dir, with the go.mod that -modfile names in
// place of its own, or "".
func (in *ModuleInputs) main(dir, alternative string, replaced map[string]bool) {
	path := filepath.Join(dir, "go.mod")
	in.Files = append(in.Files, path, filepath.Join(dir, "go.sum"))
	in.vendor(dir)
	if alternative != "" {
		path = alternative
		in.Files = append(in.Files, path, strings.TrimSuffix(path, ".mod")+".sum")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	f, err := modfile.Parse(path, data, nil)
	if err != nil {
		return
	}
	if f.Module != nil {
		m := LocalModule{Path: f.Module.Mod.Path, Dir: dir, Main: true}
		if f.Go != nil {
			m.GoVersion = f.Go.Version
		}
		in.Modules = append(in.Modules, m)
	}
	for _, r := range f.Require {
		in.Required = append(in.Required, r.Mod)
	}
	in.replace(dir, f.Replace, replaced)
}

func (in *ModuleInputs) replace(root string, directives []*modfile.Replace, replaced map[string]bool) {
	for _, versioned := range []bool{true, false} {
		for _, r := range directives {
			if (r.Old.Version != "") == versioned {
				in.Replaced = append(in.Replaced, Replacement{r.Old, r.New})
			}
		}
	}
	for _, r := range directives {
		if r.New.Version != "" {
			continue
		}
		dir := r.New.Path
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(root, dir)
		}
		if dir = filepath.Clean(dir); replaced[r.Old.Path+"\n"+dir] {
			continue
		}
		replaced[r.Old.Path+"\n"+dir] = true
		in.Modules = append(in.Modules, LocalModule{Path: r.Old.Path, Dir: dir})
		if gomod := filepath.Join(dir, "go.mod"); !slices.Contains(in.Files, gomod) {
			in.Files = append(in.Files, gomod)
		}
	}
}

func isDir(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

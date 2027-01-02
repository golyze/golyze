package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"

	"github.com/golyze/golyze/internal/gocmd"
	"github.com/golyze/golyze/internal/lazyregexp"
	"github.com/golyze/golyze/internal/load"
)

const modulePath = "github.com/golyze/golyze"

// Published names the source of a released golyze: the version of its module,
// and that of the modules in its subdirectories. Those have no tags, so theirs
// is the pseudo-version of the commit. A commit alone would do too, but the go
// command asks the network about it each time.
type Published struct{ Version, Nested string }

// PublishedSource returns what the go command recorded in this binary. It is
// the zero value for a golyze from source that nobody can download.
func PublishedSource() Published {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return Published{}
	}
	return publishedSource(info)
}

func publishedSource(info *debug.BuildInfo) Published {
	var revision string
	var at time.Time
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			revision = s.Value
		case "vcs.time":
			at, _ = time.Parse(time.RFC3339, s.Value)
		case "vcs.modified":
			if s.Value != "false" {
				return Published{}
			}
		}
	}
	const short = 12 // of a commit in a pseudo-version
	if info.Main.Path != modulePath || !strings.HasPrefix(info.Main.Version, "v") || len(revision) < short || at.IsZero() {
		return Published{}
	}
	return Published{Version: info.Main.Version, Nested: module.PseudoVersion("", "", at.UTC(), revision[:short])}
}

// source is golyze's module on disk.
type source struct {
	dir string
	// replaced has the directories of the modules that golyze's go.mod takes
	// from a subdirectory, where the module that was downloaded has none.
	replaced map[string]string
}

// findSource returns the source to build golyze from, and downloads it when it
// is that of a release.
func findSource(o Options, env []string) (source, error) {
	if o.SourceDir != "" {
		if !load.IsModuleRoot(o.SourceDir) {
			return source{}, fmt.Errorf("this golyze cannot run Go rules: it builds itself with them from the source that it was built from, which is no longer in %s; put it back there, or build or install golyze again", o.SourceDir)
		}
		return source{dir: o.SourceDir}, nil
	}
	if o.Published == (Published{}) {
		return source{}, errors.New("this golyze cannot run Go rules: it was built with -trimpath from source that is not a published version, so it does not find its own source; build it without -trimpath, or install a release")
	}
	env = append(slices.Clip(env), "GOWORK=off", "GOFLAGS=-mod=readonly")
	dirs, err := download(env, modulePath+"@"+o.Published.Version)
	if err != nil {
		return source{}, err
	}
	src := source{dir: dirs[0], replaced: map[string]string{}}
	mf, err := readMod(src.dir)
	if err != nil {
		return source{}, err
	}
	// A module leaves out subdirectories that are modules of their own.
	var names, queries []string
	for _, r := range mf.Replace {
		if r.New.Version == "" && modfile.IsDirectoryPath(r.New.Path) {
			names = append(names, r.Old.Path)
			queries = append(queries, path.Join(modulePath, r.New.Path)+"@"+o.Published.Nested)
		}
	}
	if len(queries) == 0 {
		return src, nil
	}
	dirs, err = download(env, queries...)
	if err != nil {
		return source{}, err
	}
	for i, name := range names {
		src.replaced[name] = dirs[i]
	}
	return src, nil
}

// sayIfSlow tells why the first run of a release with Go rules takes long. The
// result ends that.
func sayIfSlow(o Options) (stop func() bool) {
	if o.Log == nil || o.SourceDir != "" {
		return func() bool { return true }
	}
	return time.AfterFunc(3*time.Second, func() {
		fmt.Fprintln(o.Log, "golyze: building golyze with your Go rules; the first time, this downloads its source and can take a minute or two")
	}).Stop
}

// download returns the directories of modules, in the order given.
func download(env []string, modules ...string) ([]string, error) {
	// The go command obeys the go line of a go.mod in any directory above, and
	// others can write to the one for temporary files.
	in := gocmd.In{Dir: string(filepath.Separator), Env: env}
	r, runErr := in.Run(context.Background(), append([]string{"mod", "download", "-json"}, modules...)...)
	var dirs []string
	dec := json.NewDecoder(bytes.NewReader(r.Stdout))
	for {
		var m struct{ Dir, Error string }
		if err := dec.Decode(&m); err != nil {
			break
		}
		if m.Error != "" {
			return nil, downloadError(m.Error)
		}
		dirs = append(dirs, filepath.FromSlash(m.Dir))
	}
	if runErr != nil || len(dirs) != len(modules) {
		reason := r.Stderr
		if reason == "" {
			reason = fmt.Sprintf("go mod download printed %d of %d modules: %v", len(dirs), len(modules), runErr)
		}
		return nil, downloadError(reason)
	}
	return dirs, nil
}

// tooOld matches what the go command says of a module that needs a later Go, when
// GOTOOLCHAIN keeps it from getting one.
var tooOld = lazyregexp.New(`requires go >= (\S+) \(running go ([^\s;)]+)(?:; GOTOOLCHAIN=([^\s)]+))?`)

// needsLaterGo says what to do when the go command said that what needs a later Go, or
// returns nil. What go itself names is a file of golyze, which the user does not know.
func needsLaterGo(what, said string) error {
	m := tooOld.Get().FindStringSubmatch(said)
	if m == nil {
		return nil
	}
	keeps := ""
	if m[3] != "" {
		keeps = fmt.Sprintf(", and GOTOOLCHAIN=%s keeps it from downloading a later one", m[3])
	}
	return fmt.Errorf("%s needs Go %s or later: the go command is of Go %s%s. Set GOTOOLCHAIN=auto, or install a later Go. In GitHub Actions, actions/setup-go sets GOTOOLCHAIN=local for the steps after it, so set auto under env of the step that runs golyze", what, m[1], m[2], keeps)
}

func downloadError(reason string) error {
	if err := needsLaterGo("building golyze with Go rules", reason); err != nil {
		return fmt.Errorf("%w. For golyze from the archive of a release, %s=%s works too", err, buildEnv, BuildPrebuilt)
	}
	return fmt.Errorf("Go rules are built together with golyze's own source, and the go command could not download it:\n%s\nThe first run with Go rules needs access to %s through GOPROXY (see go env GOPROXY)", reason, modulePath) //golyze:ignore staticcheck/ST1005 Go is the name of the language
}

package config

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"

	"github.com/golyze/golyze/internal/pathname"
)

// FileName is the name of a configuration file.
const FileName = ".golyze.yaml"

// Lookup finds the configuration of each file: the nearest .golyze.yaml in its
// directory or above, or one configuration for every file.
type Lookup struct {
	every *Config
	*loader
	exists func(path string) bool
	// unsaved says that a configuration is not what its file holds.
	unsaved bool
	// place is nil when the files are where the configurations are for.
	place    Place
	placeKey string

	mu      sync.Mutex
	nearest map[string]string // directory → its configuration file, "" for none
}

// Place returns the directory whose configuration the files in dir have, or,
// with goMod, the go.mod there. Globs see the files in it too.
type Place func(dir string, goMod bool) string

// loader reads each configuration file once, however many files it applies to.
type loader struct {
	load  func(path string) (*Config, error)
	mu    sync.Mutex
	files map[string]func() (*Config, error)
}

// Every applies c to every file.
func Every(c *Config) *Lookup { return &Lookup{every: c} }

// Nearest applies to each file its nearest .golyze.yaml, and golyze's default
// configuration where there is none.
func Nearest(presets Presets) *Lookup {
	return newLookup(func(path string) (*Config, error) {
		if path == "" {
			return Default("", presets)
		}
		return Load(path, presets)
	})
}

// NearestWith is Nearest as it will be once the file at path holds data. The
// path is absolute.
func NearestWith(path string, data []byte, presets Presets) *Lookup {
	from := source{presets: presets, readFile: func(p string) ([]byte, error) {
		if p == path {
			return data, nil
		}
		return os.ReadFile(p)
	}}
	l := newLookup(func(p string) (*Config, error) {
		if p == "" {
			return Default("", presets)
		}
		return load(p, from, nil, "")
	})
	onDisk := l.exists
	l.exists = func(p string) bool { return p == path || onDisk(p) }
	l.unsaved = true
	return l
}

// Edited returns the lookup as it will be once files hold other text. The files go by
// their RealPath.
func (l *Lookup) Edited(files map[string][]byte, presets Presets) (*Lookup, error) {
	from := source{presets: presets, readFile: func(p string) ([]byte, error) {
		// A file can also be read through a link to itself.
		if real, err := filepath.EvalSymlinks(p); err == nil {
			if data, ok := files[real]; ok {
				return data, nil
			}
		}
		return os.ReadFile(p)
	}}
	if l.every != nil {
		c, err := load(l.every.Path, from, nil, "")
		if err != nil {
			return nil, err
		}
		return &Lookup{every: c, unsaved: true}, nil
	}
	out := newLookup(func(p string) (*Config, error) {
		if p == "" {
			return Default("", presets)
		}
		return load(p, from, nil, "")
	})
	out.unsaved = true
	return out, nil
}

// Unsaved reports whether a configuration is not what its file holds, so that
// nothing may take a result of this lookup for one of the files, or the
// reverse.
func (l *Lookup) Unsaved() bool {
	return l.unsaved || l.every != nil && l.every.Unsaved
}

// NearestIn is Nearest for a copy of files, of which at tells where to read one.
func NearestIn(at func(path string) string, presets Presets) *Lookup {
	from := source{presets: presets, readFile: func(p string) ([]byte, error) { return os.ReadFile(at(p)) }}
	l := newLookup(func(p string) (*Config, error) {
		if p == "" {
			return Default("", presets)
		}
		return load(p, from, nil, "")
	})
	l.exists = func(p string) bool { return Exists(at(p)) }
	return l
}

// For returns the lookup for files that are elsewhere than those it is for,
// such as a copy of them. key names what place depends on.
func (l *Lookup) For(place Place, key string) *Lookup {
	put := func(c *Config) *Config {
		placed := *c
		placed.place = place
		return &placed
	}
	if l.every != nil {
		return &Lookup{every: put(l.every), place: place, placeKey: key}
	}
	placed := newLookup(func(path string) (*Config, error) {
		c, err := l.load(path)
		if err != nil {
			return nil, err
		}
		return put(c), nil
	})
	placed.place, placed.placeKey = place, key
	return placed
}

// WithOldIDs returns the lookup for files from before rules got the IDs that the
// configurations have. ids has the ID that a rule has now, by a configuration file
// and the ID that the comments of its files have.
func (l *Lookup) WithOldIDs(ids map[string]map[string]string) *Lookup {
	if len(ids) == 0 {
		return l
	}
	put := func(c *Config) *Config {
		old := *c
		old.OldIDs = ids[pathname.RealParent(c.Path)]
		return &old
	}
	if l.every != nil {
		return &Lookup{every: put(l.every), place: l.place, placeKey: l.placeKey}
	}
	out := newLookup(func(path string) (*Config, error) {
		c, err := l.load(path)
		if err != nil {
			return nil, err
		}
		return put(c), nil
	})
	out.exists, out.place, out.placeKey = l.exists, l.place, l.placeKey
	return out
}

// Everywhere returns the lookup with the rule id on in every file that has it in its
// configuration, at error, and with nothing ignored. An override that has it off
// without options gets those of the configuration. For a rule that cannot have others in
// some files, the engine, which sees all configurations of a run, chooses them.
func (l *Lookup) Everywhere(id string) *Lookup {
	on := func(rules map[string]Rule, options map[string]any) map[string]Rule {
		r, ok := rules[id]
		if !ok {
			return rules
		}
		if r.Level == Off && len(r.Options) == 0 {
			r.Options = options
		}
		rules = maps.Clone(rules)
		r.Level, r.TurnedOn = Error, r.Level == Off
		rules[id] = r
		return rules
	}
	put := func(c *Config) *Config {
		all := *c
		all.Ignores, all.Unsaved = nil, true
		all.Rules, all.Overrides = on(c.Rules, nil), slices.Clone(c.Overrides)
		for i, o := range all.Overrides {
			all.Overrides[i].Rules = on(o.Rules, c.Rules[id].Options)
		}
		return &all
	}
	if l.every != nil {
		return &Lookup{every: put(l.every), place: l.place, placeKey: l.placeKey}
	}
	out := newLookup(func(path string) (*Config, error) {
		c, err := l.load(path)
		if err != nil {
			return nil, err
		}
		return put(c), nil
	})
	out.exists, out.place, out.placeKey, out.unsaved = l.exists, l.place, l.placeKey, true
	return out
}

func (l *Lookup) placed(dir string, goMod bool) string {
	if l.place == nil {
		return dir
	}
	return l.place(dir, goMod)
}

// Place is Current of the configurations that the lookup finds.
func (l *Lookup) Place(file string) string {
	if l.every != nil {
		return l.every.placed(file)
	}
	dir, name := filepath.Split(file)
	return filepath.Join(l.placed(filepath.Clean(dir), name == "go.mod"), name)
}

// Current returns where file is now, when the files that the configuration
// applies to are a copy of them as they were.
func (c *Config) Current(file string) string { return c.placed(file) }

func (c *Config) placed(file string) string {
	if c.place == nil {
		return file
	}
	dir, name := filepath.Split(file)
	return filepath.Join(c.placedDir(filepath.Clean(dir), name == "go.mod"), name)
}

func (c *Config) placedDir(dir string, goMod bool) string {
	if c.place == nil {
		return dir
	}
	return c.place(dir, goMod)
}

func newLookup(load func(string) (*Config, error)) *Lookup {
	return &Lookup{
		loader:  &loader{load: load, files: map[string]func() (*Config, error){}},
		exists:  Exists,
		nearest: map[string]string{},
	}
}

// Exists reports whether there is a configuration file at path. A symbolic link
// that leads nowhere, or to itself, is one that cannot be read: were it none, the
// configuration above would apply without a word.
func Exists(path string) bool {
	_, err := os.Lstat(path)
	return !absent(err)
}

// absent reports whether err, of looking for a file, says that there is none. A disk or
// network that failed does not: reading the file then tells of it, where a run without
// the configuration could pass. Without permission for a directory above the code, as in
// a sandbox, there is nothing to read, and golyze works without.
func absent(err error) bool {
	failed := errors.Is(err, syscall.EIO) || errors.Is(err, syscall.ESTALE) || errors.Is(err, syscall.ETIMEDOUT)
	return err != nil && !failed
}

// Every returns the configuration that applies to every file, or nil when
// each file has its nearest one.
func (l *Lookup) Every() *Config { return l.every }

// Key tells this lookup apart from others that find another configuration for
// the same directory, while no file changes.
func (l *Lookup) Key() string {
	if l.every != nil {
		return "every\n" + l.every.Path + "\n" + l.every.Dir + "\n" + l.placeKey
	}
	return "nearest\n" + l.placeKey
}

// PlaceKey tells the places of the files in dir and of the go.mod in module, if
// any, apart from others that change what applies to them. It is empty for
// files that are where the configurations are for.
func (l *Lookup) PlaceKey(dir, module string) string {
	if l.place == nil {
		return ""
	}
	at := l.place(dir, false)
	if module == "" {
		if at == dir {
			return ""
		}
		return at
	}
	goMod := l.place(module, true)
	if at == dir && goMod == module {
		return ""
	}
	return at + "\n" + goMod
}

// Path returns the configuration file of the files in dir, or "" when no
// file sets it.
func (l *Lookup) Path(dir string) string { return l.pathOf(l.placed(dir, false)) }

// GoModPath is Path for the go.mod in dir.
func (l *Lookup) GoModPath(dir string) string { return l.pathOf(l.placed(dir, true)) }

func (l *Lookup) pathOf(dir string) string {
	if l.every != nil {
		return l.every.Path
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.path(dir)
}

func (l *Lookup) path(dir string) string {
	path, ok := l.nearest[dir]
	if ok {
		return path
	}
	if path = filepath.Join(dir, FileName); !l.exists(path) {
		path = ""
		for _, parent := range above(dir) {
			if path = l.path(parent); path != "" {
				break
			}
		}
	}
	l.nearest[dir] = path
	return path
}

// above returns the directories that hold dir, the one to ask first in front: the one
// its path names and, for a symbolic link, the one around what it leads to. By the
// path alone, a module that is entered through a link would lose the .golyze.yaml above
// it, and pass. By the target alone, a package that is a link out of its module would
// lose that of the module.
func above(dir string) []string {
	parent := filepath.Dir(dir)
	if parent == dir {
		return nil
	}
	if fi, err := os.Lstat(dir); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
		if real := filepath.Dir(pathname.Real(dir)); real != parent {
			return []string{parent, real}
		}
	}
	return []string{parent}
}

// In returns the configuration of the files in dir. The same file gives the
// same *Config each time.
func (l *Lookup) In(dir string) (*Config, error) {
	if l.every != nil {
		return l.every, nil
	}
	return l.File(l.Path(dir))
}

// File returns the configuration in the file at path, "" for the default one.
func (l *Lookup) File(path string) (*Config, error) {
	if l.every != nil {
		return l.every, nil
	}
	l.loader.mu.Lock()
	read, ok := l.files[path]
	if !ok {
		read = sync.OnceValues(func() (*Config, error) { return l.load(path) })
		l.files[path] = read
	}
	l.loader.mu.Unlock()
	return read()
}

// notRead are the names that a configuration file is given by mistake.
var notRead = []string{"golyze.yaml", "golyze.yml", ".golyze.yml"}

// MisnamedIn lists the files in dir that look like a configuration file and that no
// lookup reads because of their name.
func MisnamedIn(dir string) []string {
	var out []string
	for _, name := range notRead {
		path := filepath.Join(dir, name)
		if fi, err := os.Stat(path); err == nil && fi.Mode().IsRegular() {
			out = append(out, path)
		}
	}
	return out
}

// Misnamed lists, sorted, the files in these directories and above them that
// look like a configuration file and that no lookup reads because of their name.
func (l *Lookup) Misnamed(dirs []string) []string {
	if l.every != nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	var climb func(dir string)
	climb = func(dir string) {
		if seen[dir] {
			return
		}
		seen[dir] = true
		out = append(out, MisnamedIn(dir)...)
		for _, parent := range above(dir) {
			climb(parent)
		}
	}
	for _, dir := range dirs {
		climb(dir)
	}
	slices.Sort(out)
	return out
}

// Absent lists where a .golyze.yaml would change which one the files in dirs,
// or the go.mod in modules, have, were it added.
func (l *Lookup) Absent(dirs, modules []string) []string {
	if l.every != nil {
		return nil
	}
	out := map[string]bool{}
	var add func(dir string)
	add = func(dir string) {
		path := filepath.Join(dir, FileName)
		if out[path] || l.pathOf(dir) == path {
			return
		}
		out[path] = true
		for _, parent := range above(dir) {
			add(parent)
			if l.pathOf(parent) != "" {
				return
			}
		}
	}
	for _, dir := range dirs {
		add(l.placed(dir, false))
	}
	for _, dir := range modules {
		add(l.placed(dir, true))
	}
	return slices.Sorted(maps.Keys(out))
}

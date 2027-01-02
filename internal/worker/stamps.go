package worker

import (
	"cmp"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/golyze/golyze/internal/pathname"
)

// A build reads the rules between two calls of contentOf. An edit that is undone in
// that time, as by switching a branch back and forth, leaves the content of both calls
// equal, and only the file system knows of it.

// stamp is what the file system says of a file or directory. A change gives it another
// one, also when a tool puts the old content and modification time back: no program
// sets the time of the last change. That of a directory changes with its list of names.
type stamp struct {
	dev, ino         uint64
	size             int64
	modified, change int64 // Unix time in nanoseconds
	link             bool
}

// stamps are those of what decides about a build, by path.
type stamps struct {
	since time.Time
	of    map[string]stamp
	// ways has the directories above, where only a symbolic link has a stamp: any file
	// that is made next to a checkout changes the others.
	ways map[string]stamp
	// doubt says why a change could go unseen.
	doubt string
	// wait is how long ago the last change has to be for the clock to tell a new one.
	wait time.Duration
}

func newStamps() *stamps {
	return &stamps{since: time.Now(), of: map[string]stamp{}, ways: map[string]stamp{}}
}

// add stamps path, which does not have to exist, and what it leads to when it is a
// symbolic link.
func (s *stamps) add(path string) {
	if _, ok := s.of[path]; ok {
		return
	}
	st := s.stamp(path)
	s.settled(path, st)
	s.of[path] = st
	if st.link {
		s.add(s.target(path))
	}
	s.way(filepath.Dir(path))
}

func (s *stamps) way(dir string) {
	for {
		if _, ok := s.ways[dir]; ok {
			return
		}
		st := s.stamp(dir)
		if !st.link {
			st = stamp{}
		}
		s.ways[dir] = st
		if st.link {
			s.settled(dir, st)
			s.way(s.target(dir))
		}
		dir = filepath.Dir(dir)
	}
}

// target is where the symbolic link at path leads.
func (s *stamps) target(path string) string {
	to, err := os.Readlink(path)
	if err != nil {
		s.unsure(err.Error())
		return path
	}
	if !filepath.IsAbs(to) {
		to = filepath.Join(pathname.Real(filepath.Dir(path)), to)
	}
	return to
}

func (s *stamps) stamp(path string) stamp {
	st, err := stampOf(path)
	if err != nil {
		s.unsure(err.Error())
	}
	return st
}

// settled makes sure that a change from now on gives path another stamp than st.
func (s *stamps) settled(path string, st stamp) {
	// A change in the same tick of the file system's clock would leave the time as it is.
	// Ticks of Linux take 10 ms at most. Whole seconds are of a file system that has no
	// parts of them, and FAT counts in twos.
	tick := 20 * time.Millisecond
	if st.change%int64(time.Second) == 0 {
		tick = 2 * time.Second
	}
	if !time.Unix(0, st.change).Before(s.since.Add(-tick)) {
		s.unsure(path + " changed right before the build")
		s.wait = max(s.wait, tick)
	}
}

func (s *stamps) unsure(why string) {
	if s.doubt == "" {
		s.doubt = why
	}
}

// addGoFiles stamps the Go files in dir, also those that a constraint leaves out now.
func (s *stamps) addGoFiles(dir string) {
	s.add(dir)
	files, _ := fs.Glob(os.DirFS(dir), "*.go")
	for _, name := range files {
		s.add(filepath.Join(dir, name))
	}
}

// addPackage stamps what decides which files the package in dir, of the module in
// modDir, has: also those that a constraint leaves out now, and a go.mod between the
// two directories, which would make it a package of another module.
func (s *stamps) addPackage(dir, modDir string, embeds []string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		s.unsure(err.Error())
	}
	for _, e := range entries {
		if !e.IsDir() {
			s.add(filepath.Join(dir, e.Name()))
		}
	}
	s.add(filepath.Join(modDir, "go.mod"))
	s.add(modDir)
	for d := dir; inDir(d, modDir); d = filepath.Dir(d) {
		s.add(d)
	}
	if len(embeds) == 0 {
		return
	}
	for _, name := range embeds {
		s.add(filepath.Join(dir, filepath.FromSlash(name)))
	}
	// A pattern can match a file that is made in a directory without any now.
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case !d.IsDir():
			return nil
		case d.Name() == ".git": // go:embed refuses it, and git writes there at any time
			return filepath.SkipDir
		}
		s.add(path)
		return nil
	})
	if err != nil {
		s.unsure(err.Error())
	}
}

// touched says what may have changed since before was taken, and is empty when nothing
// has.
func (s *stamps) touched(before *stamps) string {
	return cmp.Or(before.doubt, s.changed(before), s.doubt)
}

// changed is touched without the doubts.
func (s *stamps) changed(before *stamps) string {
	for _, m := range [][2]map[string]stamp{{before.of, s.of}, {before.ways, s.ways}} {
		all := maps.Clone(m[0])
		maps.Copy(all, m[1])
		for _, path := range slices.Sorted(maps.Keys(all)) {
			if m[0][path] != m[1][path] {
				return path + " changed during the build"
			}
		}
	}
	return ""
}

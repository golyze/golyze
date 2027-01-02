package changed

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/gocmd"
	"github.com/golyze/golyze/internal/lazyregexp"
)

// The settings with which the C compiler finds headers. An absolute path in
// them that leads into the repository leads into the tree for a run there.
var (
	// flagSettings are those of the go command, lists of flags, which can also
	// come from go env -w. The first word of a command is its program.
	flagSettings    = []string{"CGO_CFLAGS", "CGO_CPPFLAGS", "CGO_CXXFLAGS", "CGO_FFLAGS", "CGO_LDFLAGS"}
	commandSettings = []string{"CC", "CXX"}
	// pathSettings are lists of directories in the environment.
	pathSettings = []string{"CPATH", "C_INCLUDE_PATH", "CPLUS_INCLUDE_PATH", "OBJC_INCLUDE_PATH", "PKG_CONFIG_PATH", "PKG_CONFIG_LIBDIR"}
)

// goEnv returns the settings of the go command that a tree has values of its own
// for.
func goEnv(dir string) map[string]string {
	names := slices.Concat([]string{"GOFLAGS"}, flagSettings, commandSettings)
	out := map[string]string{}
	if text, err := (gocmd.In{Dir: dir}).Output(context.Background(), append([]string{"env", "-json"}, names...)...); err == nil && json.Unmarshal(text, &out) == nil {
		return out
	}
	for _, name := range names {
		out[name] = os.Getenv(name)
	}
	return out
}

// environment returns the settings that are others in the tree, as entries of an
// environment.
func (t *Tree) environment() []string {
	var out []string
	for i, name := range slices.Concat(flagSettings, commandSettings) {
		value := t.settings[name]
		words, err := splitQuoted(value)
		if err != nil {
			continue // go reports it
		}
		first := 0
		if i >= len(flagSettings) {
			first = 1
		}
		for i := min(first, len(words)); i < len(words); i++ {
			words[i] = t.moved(words[i], "")
		}
		// Written as before when nothing changed, which is most often.
		if now, err := joinQuoted(words); err == nil && !sameWords(value, words) {
			out = append(out, name+"="+now)
		}
	}
	for _, name := range pathSettings {
		value := os.Getenv(name)
		if now := t.moved(value, string(filepath.ListSeparator)); now != value {
			out = append(out, name+"="+now)
		}
	}
	return out
}

func sameWords(value string, words []string) bool {
	had, err := splitQuoted(value)
	return err == nil && slices.Equal(had, words)
}

// pathStart matches what can stand in front of a path in a flag, as in -I/a,
// -isystem=/a, -Wl,-rpath,/a and -DNAME="/a".
var pathStart = lazyregexp.New(`^(-[A-Za-z]+)?$|[=,:;"'@]$`)

// moved returns a word with its absolute paths into the repository as paths into
// the tree. A path ends where separators or a character of pathStart does.
func (t *Tree) moved(word, separators string) string {
	var out strings.Builder
	for rest := word; rest != ""; {
		i := strings.IndexByte(rest, filepath.Separator)
		if i < 0 {
			out.WriteString(rest)
			break
		}
		before := out.String() + rest[:i]
		end := i + strings.IndexAny(rest[i:]+",", `,:;"'`+separators)
		path := rest[i:end]
		if _, in := t.repo.Rel(path); in && pathStart.Get().MatchString(before) {
			path = t.Path(path)
		}
		out.WriteString(rest[:i] + path)
		rest = rest[end:]
	}
	return out.String()
}

// relink makes the symbolic links of the tree that git has lead where they lead in the
// working tree: into the repository to the tree's own file, by a relative path, and out
// of it by an absolute one, since the tree does not have what lies beside the repository.
func (t *Tree) relink(index string) error {
	top := t.Path(t.repo.Root)
	out, err := t.repo.git(call{env: []string{"GIT_WORK_TREE=" + top, "GIT_INDEX_FILE=" + index}}, "ls-files", "--stage", "-z")
	if err != nil {
		return err
	}
	in, err := os.OpenRoot(top)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	for entry := range strings.SplitSeq(string(out), "\x00") {
		if !strings.HasPrefix(entry, "120000 ") {
			continue
		}
		_, name, _ := strings.Cut(entry, "\t")
		to, err := in.Readlink(name)
		if err != nil {
			continue // a file where the system has no links
		}
		had := to
		if !filepath.IsAbs(to) {
			to = filepath.Join(t.repo.Root, filepath.Dir(name), to)
			if _, inRepo := relTo(t.repo.Root, to); inRepo {
				continue
			}
		}
		_, inRepo := t.repo.Rel(to)
		if !inRepo {
			// By way of a link beside the repository it can lead back to the files as they
			// are now, in which a new finding would count as old.
			if real, err := filepath.EvalSymlinks(to); err == nil {
				if _, inRepo = t.repo.Rel(real); inRepo {
					to = real
				}
			}
		}
		if inRepo {
			if to, err = filepath.Rel(filepath.Dir(filepath.Join(top, name)), t.Path(to)); err != nil {
				return err
			}
		}
		if to == had {
			continue
		}
		if err := in.Remove(name); err != nil {
			return err
		}
		if err := in.Symlink(to, name); err != nil {
			return fmt.Errorf("%s cannot be a link in the copy of the repository: %w", name, err)
		}
	}
	return nil
}

// headerFiles returns the files that the C compiler read, by their own names and
// by those without symbolic links, through which the tree copies nothing.
func headerFiles(headers []string) []string {
	var out []string
	for _, h := range headers {
		out = append(out, filepath.Clean(h))
		if real, err := filepath.EvalSymlinks(h); err == nil && real != out[len(out)-1] {
			out = append(out, real)
		}
	}
	return out
}

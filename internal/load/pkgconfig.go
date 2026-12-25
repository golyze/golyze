package load

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// PkgConfig is what pkg-config answered for the #cgo lines of a package. The
// answer comes from .pc files that golyze does not know, found through
// variables that differ between implementations of pkg-config, so asking again
// is what tells whether it still holds.
type PkgConfig struct {
	Command string
	Args    []string
	Dir     string
	Answer  string
}

// Holds reports whether pkg-config answers the same now.
func (c PkgConfig) Holds() bool {
	answer, err := c.ask(context.Background(), nil)
	return err == nil && answer == c.Answer
}

func (c PkgConfig) ask(ctx context.Context, env []string) (string, error) {
	cmd := exec.CommandContext(ctx, c.Command, c.Args...)
	cmd.Dir = c.Dir
	cmd.Env = env
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", &pkgConfigError{said: strings.TrimSpace(stdout.String() + stderr.String()), err: err}
	}
	return stdout.String(), nil
}

// pkgConfigError is a pkg-config that failed or did not run.
type pkgConfigError struct {
	said string // what it printed
	err  error
}

// Error is what the go command says for the same, which rejection reads.
func (e *pkgConfigError) Error() string {
	if e.said == "" {
		return e.err.Error()
	}
	return "# [pkg-config]\n" + e.said
}

func (e *pkgConfigError) Unwrap() error { return e.err }

// SamePkgConfig reports whether pkg-config gives all the answers again.
func SamePkgConfig(answers []PkgConfig) bool {
	same := make([]bool, len(answers))
	var wg sync.WaitGroup
	for i, c := range answers {
		wg.Go(func() { same[i] = c.Holds() })
	}
	wg.Wait()
	return !slices.Contains(same, false)
}

// pkgConfigs asks pkg-config once per package for what both the cgo step and
// the cache of a run need.
type pkgConfigs struct {
	ctx     context.Context
	env     []string
	command string
	mu      sync.Mutex
	asked   map[string]func() (*PkgConfig, error) // by package path
}

func newPkgConfigs(ctx context.Context, env []string, command string) *pkgConfigs {
	if command == "" {
		command = "pkg-config"
	}
	return &pkgConfigs{ctx: ctx, env: env, command: command, asked: map[string]func() (*PkgConfig, error){}}
}

func (c *pkgConfigs) of(p *Package) (*PkgConfig, error) {
	c.mu.Lock()
	ask := c.asked[p.PkgPath]
	if ask == nil {
		ask = sync.OnceValues(func() (*PkgConfig, error) {
			args, ok := pkgConfigArgs(p.cgo.pkgConfig)
			if !ok {
				return nil, errPkgConfigArgs
			}
			q := &PkgConfig{Command: c.command, Args: args, Dir: p.Dir}
			var err error
			q.Answer, err = q.ask(c.ctx, c.env)
			if err != nil && c.ctx.Err() != nil {
				err = c.ctx.Err() // no fault of the package
			}
			return q, err
		})
		c.asked[p.PkgPath] = ask
	}
	c.mu.Unlock()
	return ask()
}

// PkgConfig returns what pkg-config answers for the #cgo lines of p, or nil for
// a package that does not ask it. The error is that of pkg-config, or says that
// only the go command can ask.
func (g *Graph) PkgConfig(p *Package) (*PkgConfig, error) {
	if !p.RunsCgo || len(p.cgo.pkgConfig) == 0 || g.pkgConfigs == nil {
		return nil, nil
	}
	c, err := g.pkgConfigs.of(p)
	if err != nil {
		return nil, fmt.Errorf("pkg-config: %w", err)
	}
	return c, nil
}

// PkgConfigs returns what pkg-config answers for all packages. known is false
// when it, or golyze, has no answer for one of them.
func (g *Graph) PkgConfigs() (answers []PkgConfig, known bool) {
	known = true
	seen := map[string]bool{}
	for _, p := range g.Packages {
		if seen[p.PkgPath] {
			continue
		}
		seen[p.PkgPath] = true
		switch c, err := g.PkgConfig(p); {
		case err != nil:
			known = false
		case c != nil:
			answers = append(answers, *c)
		}
	}
	return answers, known
}

var errPkgConfigArgs = errors.New("only the go command can tell whether it allows the arguments")

// pkgConfigOptions are the options of a #cgo pkg-config line that golyze passes
// on too, from validPkgConfigFlags of cmd/go/internal/work/security.go. With
// another one, only the go command knows the answer, so nothing of the package
// is taken from the cache.
var pkgConfigOptions = []string{
	`--define-prefix`,
	`--define-variable=[A-Za-z_][A-Za-z0-9_]*=[^@\-=$][^@\-$]*`,
	`--static`,
}

var allowedPkgConfigOption = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`^(?:` + strings.Join(pkgConfigOptions, "|") + `)$`)
})

// pkgConfigArgs are the arguments with which the go command asks for the C
// compiler's flags, and false when it may refuse to.
func pkgConfigArgs(names []string) ([]string, bool) {
	args := []string{"--cflags"}
	var pkgs []string
	for _, name := range names {
		switch {
		case name == "--":
		case !strings.HasPrefix(name, "--"):
			pkgs = append(pkgs, name)
		case !allowedPkgConfigOption().MatchString(name):
			return nil, false
		default:
			args = append(args, name)
		}
	}
	return slices.Concat(args, []string{"--"}, pkgs), allowsPkgConfig(pkgs)
}

package cli

import (
	"encoding/gob"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/wadackel/golyze/internal/cache"
	"github.com/wadackel/golyze/internal/config"
	"github.com/wadackel/golyze/internal/engine"
	"github.com/wadackel/golyze/internal/linters"
	"github.com/wadackel/golyze/internal/pattern"
	"github.com/wadackel/golyze/internal/report"
	"github.com/wadackel/golyze/internal/worker"
)

// Throwaway prototype: a worker without the built-in linters runs the Go
// rules next to this process, which runs everything else.

func slimOn() bool { return os.Getenv("GOLYZE_EXP_SLIM") != "" }

// slimOut is set in the worker: where it leaves its result.
func slimOut() string {
	if engine.IsWorker {
		return os.Getenv("GOLYZE_EXP_OUT")
	}
	return ""
}

type slimResult struct {
	Issues []report.Issue
	Errors []string
}

func keepRules(cfg *config.Config, keep func(id string) bool) {
	f := func(m map[string]config.Rule) map[string]config.Rule {
		out := map[string]config.Rule{}
		for id, r := range m {
			if keep(id) {
				out[id] = r
			}
		}
		return out
	}
	cfg.Rules = f(cfg.Rules)
	for i := range cfg.Overrides {
		cfg.Overrides[i].Rules = f(cfg.Overrides[i].Rules)
	}
}

func keepGoRules(cfg *config.Config) {
	names := map[string]bool{}
	for _, a := range engine.GoRules {
		names["local/"+a.Name] = true
	}
	keepRules(cfg, func(id string) bool { return names[id] })
}

func writeSlim(path string, res *engine.Result) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	out := slimResult{}
	for _, is := range res.Issues {
		if strings.HasPrefix(is.Rule, "local/") {
			out.Issues = append(out.Issues, is)
		}
	}
	for _, e := range res.Errors {
		out.Errors = append(out.Errors, e.Error())
	}
	return gob.NewEncoder(f).Encode(out)
}

// startSlim starts the worker when Go rules are enabled, takes them out of
// cfg, and returns what merges the worker's result into this process's.
func startSlim(cfg *config.Config, args []string, stderr io.Writer) (func(*engine.Result) error, error) {
	dirs, err := engine.GoRuleDirs(cfg)
	if err != nil || len(dirs) == 0 {
		return nil, err
	}
	rules, err := pattern.Load(cfg.RuleDirs)
	if err != nil {
		return nil, err
	}
	patterns := map[string]bool{}
	for _, r := range rules {
		patterns["local/"+r.Name] = true
	}
	keepRules(cfg, func(id string) bool { return !strings.HasPrefix(id, "local/") || patterns[id] })
	exe, _ := os.Executable()
	id := exe
	if fi, err := os.Stat(exe); err == nil {
		id = fmt.Sprintf("%s %d %d", exe, fi.Size(), fi.ModTime().UnixNano())
	}
	tmp, err := os.CreateTemp("", "golyze-slim-*")
	if err != nil {
		return nil, err
	}
	tmp.Close()
	done := make(chan error, 1)
	go func() {
		bin, err := worker.Build(worker.Options{CacheDir: cache.DefaultDir(), RuleDirs: dirs, SourceDir: engine.SourceDir(), BuildID: id})
		if err != nil {
			done <- err
			return
		}
		cmd := exec.Command(bin, append([]string{"run"}, args...)...)
		cmd.Stderr = stderr
		cmd.Env = append(os.Environ(), "GOLYZE_EXP_OUT="+tmp.Name(), "GOLYZE_EXP_BASE="+id, "GOLYZE_EXP_PKGS="+filepath.Join(filepath.Dir(bin), "pkgs.json"))
		done <- cmd.Run()
	}()
	return func(res *engine.Result) error {
		defer os.Remove(tmp.Name())
		if err := <-done; err != nil {
			return err
		}
		f, err := os.Open(tmp.Name())
		if err != nil {
			return err
		}
		defer f.Close()
		var w slimResult
		if err := gob.NewDecoder(f).Decode(&w); err != nil {
			return err
		}
		for _, e := range w.Errors {
			res.Errors = append(res.Errors, errors.New(e))
		}
		// The rank the linter "local" has among the others.
		local := 0
		for _, l := range linters.All() {
			for _, c := range l.Checks {
				if (l.Reporter || l.Name < "local") && c.Rank() >= local {
					local = c.Rank() + 1
				}
			}
		}
		for i := range res.Issues {
			res.Issues[i].Order[0] *= 10000
		}
		for _, is := range w.Issues {
			is.Order[0] += (local-1)*10000 + 1
			res.Issues = append(res.Issues, is)
		}
		res.Issues = (&report.Processor{UniqByLine: true}).Finish(res.Issues)
		return nil
	}, nil
}

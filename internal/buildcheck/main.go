// Command buildcheck compares golyze run with the go command on the inputs of
// Go's own tests: the files of test/, those of internal/types/testdata, and the
// file trees of the scripts that test cmd/go. Code that go build, go vet or go
// test cannot build has to fail in golyze, and code that they build has to pass
// its type check. It runs from the repository's root.
package main

import (
	"bufio"
	"cmp"
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/golyze/golyze/internal/tempdir"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "buildcheck: %q\n", err.Error())
		os.Exit(1)
	}
}

// job checks some of the inputs.
type job struct {
	inputs []string
	do     func() []difference
}

func run() error {
	source := flag.String("source", "", "a source tree of Go, which has the inputs; without it, that of the installed Go is fetched from GitHub")
	list := flag.String("list", "", "a file with the inputs to use, one path relative to -source in each line; without it, all of them")
	binary := flag.String("golyze", "", "the golyze to check; without it, one built from the working tree")
	only := flag.String("run", "", "use only the inputs whose name matches this regular expression")
	procs := flag.Int("j", max(1, runtime.GOMAXPROCS(0)/3), "how many modules to check at once")
	shard := flag.String("shard", "1/1", "check only this part of the modules, as in 2/5")
	limit := flag.Duration("timeout", time.Minute, "how long one command may take")
	settings := flag.String("env", "", "settings of go for both, such as GOARCH=386,CGO_ENABLED=0; known differences may be gone then")
	verbose := flag.Bool("v", false, "print what each tool says about a difference")
	flag.Parse()
	match, err := regexp.Compile(*only)
	if err != nil {
		return err
	}
	var part, of int
	if n, err := fmt.Sscanf(*shard, "%d/%d", &part, &of); n != 2 || err != nil || part < 1 || part > of {
		return fmt.Errorf("-shard %s is not like 2/5", *shard)
	}
	known, err := readKnown(knownFile)
	if err != nil {
		return err
	}
	work, removeWork, err := tempdir.Make("buildcheck-")
	if err != nil {
		return err
	}
	// The go command names files by their real path.
	if work, err = filepath.EvalSymlinks(work); err != nil {
		return err
	}
	defer func() { remove(work); removeWork() }()
	t, err := newTools(work, *binary)
	if err != nil {
		return err
	}
	t.limit = *limit
	if *settings != "" {
		t.env = append(t.env, strings.Split(*settings, ",")...)
	}
	root := *source
	if root == "" {
		root, err = fetchSource(context.Background(), work, runtime.Version())
	} else {
		root, err = filepath.Abs(root)
	}
	if err != nil {
		return err
	}
	names, err := inputs(root, *list)
	if err != nil {
		return err
	}

	began := time.Now()
	files, skipped := fileCases(root, names, match)
	jobs := batches(t, files)
	scripts := 0
	for _, name := range names {
		if strings.HasPrefix(name, scriptDir) && strings.HasSuffix(name, ".txt") && match.MatchString(name) {
			scripts++
			jobs = append(jobs, job{[]string{name}, func() []difference { return runScript(t, root, name) }})
		}
	}
	var mu sync.Mutex
	var found []difference
	ran := map[string]bool{}
	var wg sync.WaitGroup
	sem := make(chan struct{}, *procs)
	for i, j := range jobs {
		if i%of != part-1 {
			continue
		}
		for _, name := range j.inputs {
			ran[name] = true
		}
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			d := j.do()
			mu.Lock()
			defer mu.Unlock()
			found = append(found, d...)
		})
	}
	wg.Wait()

	if *settings != "" {
		ran = nil // known differences are those of the default settings, and can be gone here
	}
	rest, problems := unknown(found, known, root, ran)
	slices.SortFunc(rest, func(a, b difference) int {
		return cmp.Or(cmp.Compare(a.class, b.class), strings.Compare(a.name, b.name))
	})
	for i, d := range rest {
		if i == 0 || rest[i-1].class != d.class {
			fmt.Printf("\n== %s (%s)\n", d.class, d.class.key())
		}
		fmt.Printf("%s\n", d.name)
		if *verbose {
			fmt.Printf("\tgo:     %s\n\tgolyze: %s\n", indent(d.goSays), indent(d.golyzeSays))
		}
	}
	for _, p := range problems {
		fmt.Printf("\n%s\n", p)
	}
	fmt.Printf("\n%d files and %d scripts in %s; %d states compared; left out: %s\n", len(files), scripts, time.Since(began).Round(time.Second), t.compared.Load(), summary(skipped))
	fmt.Printf("%d known differences, %d others\n", len(found)-len(rest), len(rest))
	if n := len(rest) + len(problems); n > 0 {
		return fmt.Errorf("%d problems; %s takes a difference that is accepted", n, knownFile)
	}
	return nil
}
func indent(s string) string {
	return strings.ReplaceAll(strings.TrimSpace(s), "\n", "\n\t        ")
}

func summary(m map[string]int) string {
	var out []string
	for k, n := range m {
		out = append(out, fmt.Sprintf("%d %s", n, k))
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}

// inputs reads the list of inputs, or lists all that root has.
func inputs(root, list string) ([]string, error) {
	var out []string
	if list != "" {
		f, err := os.Open(list)
		if err != nil {
			return nil, err
		}
		defer func() { _ = f.Close() }()
		lines := bufio.NewScanner(f)
		for lines.Scan() {
			if name := strings.TrimSpace(lines.Text()); name != "" {
				out = append(out, name)
			}
		}
		return out, lines.Err()
	}
	for _, dir := range []string{testDir, typesDir, scriptDir} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, err := filepath.Rel(root, path)
			out = append(out, filepath.ToSlash(rel))
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

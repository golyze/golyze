package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
)

const (
	replayDeepenStep = 300
	replayMaxDepth   = 3000
)

type replayEdit struct {
	Commit, File, Kind string
	before, after      []byte
}

// ReplaySample is one line of replay/samples.jsonl: one tool's cached run
// after one edit. Only golyze's runs are compared with an empty-cache run;
// golyze-base's are there to time against on the same machine.
type ReplaySample struct {
	Tool    string  `json:"tool"`
	Repo    string  `json:"repo"`
	Commit  string  `json:"commit"`
	File    string  `json:"file"`
	Kind    string  `json:"kind"`
	WallSec float64 `json:"wallSec"`
	CPUSec  float64 `json:"cpuSec"`
	// BeforeTypeErrors counts the type errors of the state before the edit:
	// a later commit to another file can use what this one adds, and the
	// packages that fail to check then had no cache entry to reuse.
	BeforeTypeErrors int `json:"beforeTypeErrors"`
	replayWork
	CachedIssues int  `json:"cachedIssues"`
	FreshIssues  int  `json:"freshIssues"`
	Checked      bool `json:"checked"`
	Same         bool `json:"same"`
}

type replayOpts struct {
	commits int
	golyze  string // golyze configuration
	out     string // run directory
}

// replay applies each repository's recent single-file commits as edits to
// today's tree, the way an agent edits: it times golyze on a cache that holds
// the state before the edit, and compares the issues with a run on an empty
// cache.
func replay(c *Corpus, w Workdir, repos []Repo, tools []linter, o replayOpts, out io.Writer) error {
	dir := filepath.Join(o.out, "replay")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.Create(filepath.Join(dir, "samples.jsonl"))
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	enc := json.NewEncoder(f)
	var samples []ReplaySample
	for _, r := range repos {
		logf("replay %s", r.Name)
		got, err := replayRepo(c, w, r, tools, o, dir, enc)
		samples = append(samples, got...)
		if err != nil {
			return fmt.Errorf("%s: %w", r.Name, err)
		}
	}
	return writeReplayReport(out, samples, repoNames(repos))
}

func repoNames(repos []Repo) []string {
	var names []string
	for _, r := range repos {
		names = append(names, r.Name)
	}
	return names
}

func replayRepo(c *Corpus, w Workdir, r Repo, tools []linter, o replayOpts, dir string, enc *json.Encoder) (samples []ReplaySample, err error) {
	pkgs, err := goList(c, w, r)
	if err != nil {
		return nil, err
	}
	repoDir := w.repo(r)
	own, err := ownFiles(repoDir, pkgs)
	if err != nil {
		return nil, err
	}
	edits, err := replayCandidates(repoDir, own, o.commits)
	if err != nil {
		return nil, err
	}
	logf("replay %s: %d edits", r.Name, len(edits))
	opts := func(cache string) runOpts {
		return runOpts{golyze: o.golyze, cache: cache, gocache: w.gocache("warm", r)}
	}
	fresh := filepath.Join(dir, r.Name+"-cache-fresh")
	defer func() { _ = os.RemoveAll(fresh) }()
	warm := map[string]string{}
	for _, t := range tools {
		warm[t.name] = filepath.Join(dir, r.Name+"-cache-"+t.name)
		defer func() { _ = os.RemoveAll(warm[t.name]) }()
	}
	for i, e := range edits {
		path := filepath.Join(repoDir, filepath.FromSlash(e.File))
		// Alternating which tool goes first keeps a drift in the machine's
		// speed out of the comparison.
		order := slices.Clone(tools)
		if i%2 == 1 {
			slices.Reverse(order)
		}
		for _, t := range order {
			var ref *runOpts
			if t.name == "golyze" {
				f := opts(fresh)
				ref = &f
			}
			s, err := replayOne(c, w, r, t, e, path, opts(warm[t.name]), ref)
			if err != nil {
				return samples, fmt.Errorf("%s %s %s: %w", t.name, e.Commit[:10], e.File, err)
			}
			samples = append(samples, s)
			if err := enc.Encode(s); err != nil {
				return samples, err
			}
		}
	}
	return samples, nil
}

// replayOne leaves the file as it was found, whatever happens. The state after
// every edit is that of HEAD, so it empties the warm cache first: after an
// earlier edit it would hold the results that this run is timed to compute.
func replayOne(c *Corpus, w Workdir, r Repo, golyze linter, e replayEdit, path string, warm runOpts, fresh *runOpts) (s ReplaySample, err error) {
	defer func() {
		if rerr := saveFile(path, e.after); err == nil {
			err = rerr
		}
	}()
	if err := saveFile(path, e.before); err != nil {
		return s, err
	}
	if err := removeAll(warm.cache); err != nil {
		return s, err
	}
	// Before both runs, since the environment is part of what a cached run depends on.
	warm.log = true
	// The state before the edit may not compile. Its issues, type errors
	// included, are what the cache holds, so a failure here is not one.
	beforeTypeErrors := 0
	if before, err := lint(c, w, golyze, r, warm); err != nil {
		logf("replay %s %s: before state: %v", r.Name, e.Commit[:10], err)
	} else {
		for _, is := range before.Report.Issues {
			if is.FromLinter == "typecheck" {
				beforeTypeErrors++
			}
		}
	}
	if err := saveFile(path, e.after); err != nil {
		return s, err
	}
	cached, err := lint(c, w, golyze, r, warm)
	if err != nil {
		return s, err
	}
	s = ReplaySample{
		Tool: golyze.name, Repo: r.Name, Commit: e.Commit, File: e.File, Kind: e.Kind,
		WallSec:          cached.Usage.Wall.Seconds(),
		CPUSec:           (cached.Usage.User + cached.Usage.Sys).Seconds(),
		BeforeTypeErrors: beforeTypeErrors,
		replayWork:       readWork(cached.Log),
		CachedIssues:     len(cached.Report.Issues),
		Same:             true,
	}
	if fresh == nil {
		return s, nil
	}
	if err := removeAll(fresh.cache); err != nil {
		return s, err
	}
	ref, err := lint(c, w, golyze, r, *fresh)
	if err != nil {
		return s, err
	}
	s.Checked = true
	s.FreshIssues = len(ref.Report.Issues)
	s.Same = reflect.DeepEqual(cached.Report.Issues, ref.Report.Issues)
	return s, nil
}

// ownFiles lists, as slash paths from the repository root, the Go files of
// the packages the repository's patterns select.
func ownFiles(repoDir string, pkgs []listedPackage) (map[string]bool, error) {
	root, err := filepath.EvalSymlinks(repoDir)
	if err != nil {
		return nil, err
	}
	own := map[string]bool{}
	for _, p := range pkgs {
		if p.DepOnly || p.Standard {
			continue
		}
		dir, err := filepath.EvalSymlinks(p.Dir)
		if err != nil {
			continue
		}
		for _, files := range [][]string{p.GoFiles, p.CgoFiles, p.TestGoFiles, p.XTestGoFiles} {
			for _, f := range files {
				if rel, err := filepath.Rel(root, filepath.Join(dir, f)); err == nil && !strings.HasPrefix(rel, "..") {
					own[filepath.ToSlash(rel)] = true
				}
			}
		}
	}
	return own, nil
}

// replayCandidates returns the newest commits on HEAD's first-parent line
// that changed one own Go file, and left it as it is at HEAD, oldest first.
// A shallow clone is deepened until there are enough, or history or the
// depth limit ends; HEAD never moves.
func replayCandidates(repoDir string, own map[string]bool, want int) ([]replayEdit, error) {
	shallow, err := gitOut(repoDir, "rev-parse", "--is-shallow-repository")
	if err != nil {
		return nil, err
	}
	deepened := 0
	rejected := map[string]bool{}
	for {
		var found []replayEdit
		commits, err := firstParentSingleFileEdits(repoDir)
		if err != nil {
			return nil, err
		}
		for _, cf := range commits {
			if len(found) == want {
				break
			}
			if rejected[cf.commit] || !own[cf.file] {
				continue
			}
			e, ok, err := replayEditOf(repoDir, cf)
			if err != nil {
				return nil, err
			}
			if !ok {
				rejected[cf.commit] = true
				continue
			}
			found = append(found, e)
		}
		if len(found) == want || strings.TrimSpace(shallow) != "true" || deepened >= replayMaxDepth {
			slicesReverse(found)
			return found, nil
		}
		// A fetch starts git gc --auto in the background, and the next
		// deepening then fails on the shallow file it rewrote.
		if err := mustRun(repoDir, nil, "git", "-c", "gc.auto=0", "-c", "maintenance.auto=false", "fetch", "-q", fmt.Sprintf("--deepen=%d", replayDeepenStep)); err != nil {
			return nil, err
		}
		deepened += replayDeepenStep
		if shallow, err = gitOut(repoDir, "rev-parse", "--is-shallow-repository"); err != nil {
			return nil, err
		}
	}
}

func slicesReverse(es []replayEdit) {
	for i, j := 0, len(es)-1; i < j; i, j = i+1, j-1 {
		es[i], es[j] = es[j], es[i]
	}
}

func gitOut(dir string, args ...string) (string, error) {
	out, err := output(dir, nil, append([]string{"git"}, args...)...)
	return string(out), err
}

type commitFile struct{ commit, file string }

// firstParentSingleFileEdits lists the commits, newest first, that modified
// exactly one .go file and nothing else. A merge counts by its diff from the
// first parent: repositories that merge every pull request have little else
// on that line.
func firstParentSingleFileEdits(repoDir string) ([]commitFile, error) {
	out, err := gitOut(repoDir, "log", "--first-parent", "--diff-merges=first-parent", "--no-renames", "--name-status", "--format=%x00%H")
	if err != nil {
		return nil, err
	}
	var res []commitFile
	for chunk := range strings.SplitSeq(out, "\x00") {
		var lines []string
		for l := range strings.SplitSeq(chunk, "\n") {
			if l != "" {
				lines = append(lines, l)
			}
		}
		if len(lines) != 2 {
			continue
		}
		status, file, ok := strings.Cut(lines[1], "\t")
		if status != "M" || !ok || !strings.HasSuffix(file, ".go") {
			continue
		}
		res = append(res, commitFile{lines[0], file})
	}
	return res, nil
}

// replayEditOf reads both versions of the commit's file. ok is false for a
// commit whose edit does not apply to today's tree, whose file is generated,
// or whose versions do not parse.
func replayEditOf(repoDir string, cf commitFile) (e replayEdit, ok bool, err error) {
	at, err := gitOut(repoDir, "rev-parse", cf.commit+":"+cf.file, "HEAD:"+cf.file)
	if err != nil {
		return e, false, nil // the file is not in HEAD, or the commit has no parent
	}
	if blobs := strings.Fields(at); len(blobs) != 2 || blobs[0] != blobs[1] {
		return e, false, nil
	}
	after, err := gitOut(repoDir, "show", cf.commit+":"+cf.file)
	if err != nil {
		return e, false, err
	}
	before, err := gitOut(repoDir, "show", cf.commit+"^:"+cf.file)
	if err != nil {
		return e, false, err
	}
	if generatedHeader.MatchString(before) || generatedHeader.MatchString(after) {
		return e, false, nil
	}
	kind, err := classifyEdit(cf.file, []byte(before), []byte(after))
	if err != nil {
		return e, false, nil
	}
	return replayEdit{Commit: cf.commit, File: cf.file, Kind: kind, before: []byte(before), after: []byte(after)}, true, nil
}

func writeReplayReport(out io.Writer, all []ReplaySample, repos []string) error {
	var samples []ReplaySample
	base := map[[2]string]float64{}
	for _, s := range all {
		switch s.Tool {
		case "golyze":
			samples = append(samples, s)
		case "golyze-base":
			base[[2]string{s.Repo, s.Commit}] = s.WallSec
		}
	}
	if len(samples) == 0 {
		return fmt.Errorf("no edit to replay")
	}
	ms := func(x float64) string { return fmt.Sprintf("%.0fms", x*1000) }
	walls := func(match func(ReplaySample) bool) (xs, bs []float64) {
		for _, s := range samples {
			if match(s) {
				xs = append(xs, s.WallSec)
				if b, ok := base[[2]string{s.Repo, s.Commit}]; ok {
					bs = append(bs, b)
				}
			}
		}
		return xs, bs
	}
	// vsBase is golyze's p50 and p95 over golyze-base's on the same edits.
	vsBase := func(xs, bs []float64) string {
		if len(bs) != len(xs) || len(xs) == 0 {
			return " | | "
		}
		return fmt.Sprintf(" | %s / %s | %.2f / %.2f", ms(percentile(bs, 50)), ms(percentile(bs, 95)),
			percentile(xs, 50)/percentile(bs, 50), percentile(xs, 95)/percentile(bs, 95))
	}
	byKind := func(title string, match func(ReplaySample) bool) {
		n := len(samples)
		if match != nil {
			n = 0
			for _, s := range samples {
				if match(s) {
					n++
				}
			}
		}
		fmt.Fprintln(out, title)
		fmt.Fprintln(out)
		fmt.Fprintln(out, "| Kind | Edits | Share | p50 | p95 | Max | golyze-base p50 / p95 | Ratio p50 / p95 |")
		fmt.Fprintln(out, "|---|---|---|---|---|---|---|---|")
		for _, k := range editKinds {
			xs, bs := walls(func(s ReplaySample) bool { return s.Kind == k && (match == nil || match(s)) })
			if len(xs) == 0 {
				continue
			}
			fmt.Fprintf(out, "| %s | %d | %.0f%% | %s | %s | %s%s |\n", k, len(xs), 100*float64(len(xs))/float64(n),
				ms(percentile(xs, 50)), ms(percentile(xs, 95)), ms(percentile(xs, 100)), vsBase(xs, bs))
		}
		fmt.Fprintln(out)
	}
	byKind("### Edits by kind\n\ngolyze's cached run after each edit. With golyze-base replayed too, its p50 / p95 on the same edits, and golyze's over it.", nil)
	byKind("### Edits whose state before type-checks\n\nThe edits above but those whose state before the edit had type errors, as when a later commit to another file uses what the edit adds.",
		func(s ReplaySample) bool { return s.BeforeTypeErrors == 0 })
	writeWork(out, samples)
	fmt.Fprintln(out, "### Edits by repository")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "| Repo | Edits | API edits | p50 (all) | p95 (all) | p50 (API) | p95 (API) | golyze-base p50 / p95 (API) | Ratio p50 / p95 (API) |")
	fmt.Fprintln(out, "|---|---|---|---|---|---|---|---|---|")
	for _, name := range repos {
		all, _ := walls(func(s ReplaySample) bool { return s.Repo == name })
		api, apiBase := walls(func(s ReplaySample) bool { return s.Repo == name && s.Kind == kindAPI })
		if len(all) == 0 {
			fmt.Fprintf(out, "| %s | 0 | 0 | | | | | | |\n", name)
			continue
		}
		apiP50, apiP95 := "", ""
		if len(api) > 0 {
			apiP50, apiP95 = ms(percentile(api, 50)), ms(percentile(api, 95))
		}
		fmt.Fprintf(out, "| %s | %d | %d | %s | %s | %s | %s%s |\n", name, len(all), len(api), ms(percentile(all, 50)), ms(percentile(all, 95)), apiP50, apiP95, vsBase(api, apiBase))
	}
	fmt.Fprintln(out)
	var bad []ReplaySample
	for _, s := range samples {
		if !s.Same {
			bad = append(bad, s)
		}
	}
	fmt.Fprintln(out, "### Mismatches")
	fmt.Fprintln(out)
	if len(bad) == 0 {
		fmt.Fprintf(out, "None: golyze's cached run's issues equal an empty-cache run's on all %d edits.\n", len(samples))
		return nil
	}
	fmt.Fprintln(out, "| Repo | Commit | File | Kind | Issues (cached / fresh) |")
	fmt.Fprintln(out, "|---|---|---|---|---|")
	for _, s := range bad {
		fmt.Fprintf(out, "| %s | %s | %s | %s | %d / %d |\n", s.Repo, s.Commit[:10], s.File, s.Kind, s.CachedIssues, s.FreshIssues)
	}
	return fmt.Errorf("%d of %d cached runs differ from fresh ones", len(bad), len(samples))
}

package load

import (
	"path/filepath"
	"slices"
	"sort"
)

// vnode is one record of the listing: a package, or a test variant or
// test copy of one.
type vnode struct {
	rec *listed
	// raw are the imports as written, imps the records they resolve to
	// (nil for "C"), and extra the dependencies go adds that are not
	// imports (cgo's, the linker's).
	raw   []string
	imps  []*vnode
	extra []*vnode
	// sorted: the record's Imports are sorted and unique, as for an
	// ordinary package; a test variant keeps go's concatenation.
	sorted bool

	// copy stands for the node in the test that copied numbers (see recompileForTest).
	copy                    *vnode
	copied, walked, reached int
}

// output builds go list's records: the packages, the test variants of the
// matched ones, and the packages recompiled for those tests, every
// package after its dependencies.
func (l *ownLister) output(matched []*ownPkg) ([]*listed, error) {
	nodes := map[*ownPkg]*vnode{}
	var plain func(p *ownPkg) *vnode
	plain = func(p *ownPkg) *vnode {
		if n := nodes[p]; n != nil {
			return n
		}
		n := &vnode{rec: l.record(p, p.bp.GoFiles, p.embed), sorted: true}
		nodes[p] = n
		n.raw, n.imps = l.aligned(p.bp.Imports, p.imports, plain)
		for _, q := range p.deps {
			n.extra = append(n.extra, plain(q))
		}
		return n
	}
	var roots []*vnode
	for _, p := range matched {
		roots = append(roots, plain(p))
	}
	if l.o.Tests {
		for i, p := range matched {
			if len(p.bp.TestGoFiles)+len(p.bp.XTestGoFiles) == 0 {
				continue
			}
			tn, err := l.testVariants(i+1, p, plain)
			if err != nil {
				return nil, err
			}
			roots = append(roots, tn...)
		}
	}
	var all []*vnode
	seen := map[*vnode]bool{}
	var walk func(n *vnode)
	walk = func(n *vnode) {
		if seen[n] {
			return
		}
		seen[n] = true
		for _, d := range n.imps {
			if d != nil {
				walk(d)
			}
		}
		for _, d := range n.extra {
			walk(d)
		}
		all = append(all, n)
	}
	for _, n := range roots {
		walk(n)
	}
	cmdline := map[*vnode]bool{}
	for _, n := range roots {
		cmdline[n] = true
	}
	out := make([]*listed, 0, len(all))
	for _, n := range all {
		r := n.rec
		r.DepOnly = !cmdline[n]
		if r.DepOnly {
			r.dropTests()
		}
		r.Imports = nil
		r.ImportMap = nil
		idx := make([]int, len(n.raw))
		for i := range idx {
			idx[i] = i
		}
		if n.sorted {
			// go sorts the imports as written, then maps each.
			sort.SliceStable(idx, func(x, y int) bool { return n.raw[idx[x]] < n.raw[idx[y]] })
			idx = slices.CompactFunc(idx, func(x, y int) bool { return n.raw[x] == n.raw[y] })
		}
		for _, i := range idx {
			raw := n.raw[i]
			final := "C"
			if d := n.imps[i]; d != nil {
				final = d.rec.ImportPath
			}
			r.Imports = append(r.Imports, final)
			if final != raw {
				if r.ImportMap == nil {
					r.ImportMap = map[string]string{}
				}
				r.ImportMap[raw] = final
			}
		}
		out = append(out, r)
	}
	return out, nil
}

// aligned pairs the imports as written with the packages they resolved
// to; resolved lacks "C".
func (l *ownLister) aligned(written []string, resolved []*ownPkg, plain func(*ownPkg) *vnode) ([]string, []*vnode) {
	raw := make([]string, 0, len(written))
	imps := make([]*vnode, 0, len(written))
	j := 0
	for _, w := range written {
		raw = append(raw, w)
		if w == "C" {
			imps = append(imps, nil)
			continue
		}
		imps = append(imps, plain(resolved[j]))
		j++
	}
	return raw, imps
}

// testVariants builds p's test records the way go list -test does: the
// package with its test files (p [p.test]), the external test package
// (p_test [p.test]), the generated main (p.test), and copies of the
// packages between them and p recompiled against the test variant.
func (l *ownLister) testVariants(test int, p *ownPkg, plain func(*ownPkg) *vnode) ([]*vnode, error) {
	bp := p.bp
	base := plain(p)
	if slices.Contains(bp.TestImports, "C") {
		return nil, decline("%s: a test file imports C", p.path)
	}
	tRaw, tImps := l.aligned(bp.TestImports, p.testImports, plain)
	xRaw, xImps := l.aligned(bp.XTestImports, p.xtestImports, plain)

	ptest := base
	if len(bp.TestGoFiles) > 0 || bp.Name == "main" {
		rec := *base.rec
		rec.GoFiles = append(slices.Clip(slices.Clone(bp.GoFiles)), bp.TestGoFiles...)
		rec.EmbedFiles = append(slices.Clone(p.embed), p.testEmbed...)
		rec.ForTest = p.path
		ptest = &vnode{
			rec:   &rec,
			raw:   append(slices.Clone(tRaw), base.raw...),
			imps:  append(slices.Clone(tImps), base.imps...),
			extra: slices.Clone(base.extra),
		}
	}
	var pxtest *vnode
	if len(bp.XTestGoFiles) > 0 {
		for i, d := range xImps {
			if d == base {
				xImps[i] = ptest
			}
		}
		pxtest = &vnode{
			rec: &listed{
				ImportPath: p.path + "_test",
				Name:       bp.Name + "_test",
				Dir:        p.dir,
				GoFiles:    bp.XTestGoFiles,
				Module:     p.module,
				ForTest:    p.path,
				EmbedFiles: p.xtestEmbed,
			},
			raw:  xRaw,
			imps: xImps,
		}
	}
	pmain := &vnode{
		rec: &listed{
			ImportPath: p.path + ".test",
			Name:       "main",
			Dir:        p.dir,
			GoFiles:    []string{"_testmain.go"},
			Module:     p.module,
		},
		sorted: true,
	}
	for _, dep := range testMainDeps {
		q, err := l.stdPackage(dep)
		if err != nil {
			return nil, err
		}
		pmain.raw = append(pmain.raw, dep)
		pmain.imps = append(pmain.imps, plain(q))
	}
	rt, err := l.stdPackage("runtime")
	if err != nil {
		return nil, err
	}
	pmain.extra = append(pmain.extra, plain(rt))
	if len(ptest.rec.GoFiles)+len(ptest.rec.CgoFiles) > 0 {
		pmain.raw = append(pmain.raw, p.path)
		pmain.imps = append(pmain.imps, ptest)
	}
	if pxtest != nil {
		pmain.raw = append(pmain.raw, p.path+"_test")
		pmain.imps = append(pmain.imps, pxtest)
	}

	if err := recompileForTest(test, p.path, base, ptest, pxtest, pmain); err != nil {
		return nil, err
	}
	for _, n := range []*vnode{ptest, pxtest} {
		if n != nil && n != base {
			n.rec.ImportPath = n.rec.ImportPath + " [" + p.path + ".test]"
		}
	}
	roots := []*vnode{pmain}
	if ptest != base {
		roots = append(roots, ptest)
	}
	if pxtest != nil {
		roots = append(roots, pxtest)
	}
	return roots, nil
}

// recompileForTest replaces, in pmain's dependencies, every package that
// imports p with a copy that imports the test variant instead, and so up
// the graph. test numbers the call: what earlier ones left in the nodes counts no more.
func recompileForTest(test int, forTest string, base, ptest, pxtest, pmain *vnode) error {
	base.copy, base.copied = ptest, test
	// The standard library imports nothing outside of it.
	outside := func(n *vnode) bool { return n.rec.Standard && !base.rec.Standard }
	var order []*vnode
	var walk func(n *vnode)
	walk = func(n *vnode) {
		if n == nil || n.walked == test || outside(n) {
			return
		}
		n.walked = test
		for _, d := range n.imps {
			walk(d)
		}
		for _, d := range n.extra {
			walk(d)
		}
		order = append(order, n)
	}
	walk(pmain)
	for _, n := range order {
		if n == base {
			continue
		}
		split := n == pmain || n == pxtest || n == ptest
		cur := n
		ensure := func() {
			if split {
				return
			}
			split = true
			rec := *n.rec
			rec.ForTest = forTest
			c := &vnode{rec: &rec, raw: n.raw, imps: slices.Clone(n.imps), extra: slices.Clone(n.extra), sorted: n.sorted}
			rec.ImportPath = n.rec.ImportPath + " [" + forTest + ".test]"
			n.copy, n.copied = c, test
			cur = c
		}
		for _, list := range []*[]*vnode{&n.imps, &n.extra} {
			for i, d := range *list {
				if d != nil && d.copied == test && d.copy != d {
					c := d.copy
					ensure()
					if list == &n.imps {
						cur.imps[i] = c
					} else {
						cur.extra[i] = c
					}
				}
			}
		}
	}
	// A test that imports, through its dependencies, the package under
	// test is an import cycle go reports.
	if ptest != base {
		var from func(n *vnode) bool
		from = func(n *vnode) bool {
			if n == nil || outside(n) {
				return false
			}
			if n == ptest {
				return true
			}
			if n.reached == test {
				return false
			}
			n.reached = test
			if slices.ContainsFunc(n.imps, from) {
				return true
			}
			return slices.ContainsFunc(n.extra, from)
		}
		if slices.ContainsFunc(ptest.imps, from) {
			return decline("%s: import cycle in test", forTest)
		}
	}
	return nil
}

// stdPackage loads a standard library package by path, for the
// dependencies go adds on its own.
func (l *ownLister) stdPackage(ip string) (*ownPkg, error) {
	return l.load(ip, filepath.Join(l.ctxt.GOROOT, "src", filepath.FromSlash(ip)), nil, true, false)
}

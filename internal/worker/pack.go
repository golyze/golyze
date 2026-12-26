package worker

import (
	"archive/zip"
	"compress/flate"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
)

// PackEnv names an object pack: what the go command keeps in its build cache of
// golyze, its dependencies and the standard library, compiled with packFlags. A
// build with Go rules that starts from it compiles the rules alone.
//
// EXPERIMENT. A release would carry the pack of its own version and platform, and
// fall back to compiling everything when the Go toolchain is another one.
const PackEnv = "GOLYZE_EXPERIMENT_PACK"

// packFlags make the go command find the objects of a pack, whatever directories the
// toolchain, the module cache and golyze's source are in.
var packFlags = []string{"-trimpath", "-gcflags=all=-dwarf=false", "-ldflags=-s -w"}

// unpackObjects writes the pack to a build cache of its own below cacheDir, once.
func unpackObjects(pack, cacheDir string) (string, error) {
	dir := filepath.Join(cacheDir, "objects")
	if _, err := os.Stat(filepath.Join(dir, "complete")); err == nil {
		return dir, nil
	}
	z, err := zip.OpenReader(pack)
	if err != nil {
		return "", err
	}
	defer func() { _ = z.Close() }()
	var next atomic.Int64
	var wg sync.WaitGroup
	errs := make([]error, runtime.GOMAXPROCS(0))
	for w := range errs {
		wg.Go(func() {
			for i := next.Add(1) - 1; i < int64(len(z.File)) && errs[w] == nil; i = next.Add(1) - 1 {
				errs[w] = extract(z.File[i], dir)
			}
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return "", err
		}
	}
	return dir, os.WriteFile(filepath.Join(dir, "complete"), nil, 0o644)
}

func extract(f *zip.File, dir string) error {
	name, err := filepath.Localize(f.Name)
	if err != nil {
		return err
	}
	name = filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	r, err := f.Open()
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	w, err := os.Create(name)
	if err != nil {
		return err
	}
	if _, err := io.Copy(w, r); err != nil {
		_ = w.Close()
		return err
	}
	return w.Close()
}

// WritePack packs the build cache in dir.
func WritePack(dir, pack string) error {
	out, err := os.Create(pack)
	if err != nil {
		return err
	}
	z := zip.NewWriter(out)
	z.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) {
		return flate.NewWriter(w, flate.BestCompression)
	})
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		w, err := z.Create(filepath.ToSlash(rel))
		if err != nil {
			return err
		}
		r, err := os.Open(path)
		if err != nil {
			return err
		}
		defer func() { _ = r.Close() }()
		_, err = io.Copy(w, r)
		return err
	})
	if err != nil {
		return err
	}
	if err := z.Close(); err != nil {
		return err
	}
	return out.Close()
}

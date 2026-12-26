// Command gocache writes a build cache of the go command to a zip archive, byte
// for byte the same for the same packages.
//
//	gocache DIR ARCHIVE UNIXTIME
//
// A release offers such an archive to build Go rules from, see internal/worker.
package main

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
)

func main() {
	if len(os.Args) != 4 {
		fmt.Fprintln(os.Stderr, "usage: gocache DIR ARCHIVE UNIXTIME")
		os.Exit(2)
	}
	if err := write(os.Args[1], os.Args[2], os.Args[3]); err != nil {
		fmt.Fprintln(os.Stderr, "gocache:", err)
		os.Exit(1)
	}
}

var (
	// The rest is for the go command to clean up with.
	kept = regexp.MustCompile(`^[0-9a-f]{2}/[0-9a-f]{64}-[ad]$`)
	// An entry ends with the time at which it was written, in nanoseconds.
	entry = regexp.MustCompile(`^(v1 [0-9a-f]{64} ([0-9a-f]{64}) [ 0-9]{20} )[ 0-9]{20}\n$`)
)

func write(dir, archive, unixTime string) error {
	seconds, err := strconv.ParseInt(unixTime, 10, 64)
	if err != nil {
		return err
	}
	out, err := os.Create(archive)
	if err != nil {
		return err
	}
	z := zip.NewWriter(out)
	z.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) { return flate.NewWriter(w, flate.BestCompression) })
	entries := 0
	// WalkDir goes in the order of the names.
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(rel)
		if !kept.MatchString(name) {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		isEntry, output := name[len(name)-1] == 'a', data
		if isEntry {
			m := entry.FindSubmatch(data)
			if m == nil {
				return fmt.Errorf("%s has a form that this command does not know: %q", name, data)
			}
			id := string(m[2])
			data = fmt.Appendf(slices.Clip(m[1]), "%20d\n", seconds*1e9)
			output, err = os.ReadFile(filepath.Join(dir, id[:2], id+"-d"))
			if err != nil {
				return err
			}
		}
		// The go command finds the index of a module by its directory on this
		// machine, so that no other machine can use it.
		if bytes.HasPrefix(output, []byte("go index ")) {
			return nil
		}
		if isEntry {
			entries++
		}
		w, err := z.Create(name)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	})
	if err == nil && entries == 0 {
		err = fmt.Errorf("%s is no build cache", dir)
	}
	return errors.Join(err, z.Close(), out.Close())
}

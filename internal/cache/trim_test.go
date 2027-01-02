package cache

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const day = 24 * time.Hour

func age(t *testing.T, path string, d time.Duration) {
	t.Helper()
	at := time.Now().Add(-d)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func files(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	if err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(dir, path)
			out = append(out, filepath.ToSlash(rel))
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func key(s string) Key { return NewHasher("test").String(s).Sum() }

// putDir stores an entry of a DirKind.
func putDir(t *testing.T, k DirKind, dir, name string) string {
	t.Helper()
	path := filepath.Join(k.In(dir), name)
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"a", "b", "done"} {
		if err := os.WriteFile(filepath.Join(path, f), []byte(f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func TestTrim(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	keep := func(path string) {
		rel, _ := filepath.Rel(dir, path)
		kept = append(kept, filepath.ToSlash(rel))
	}
	for _, k := range kinds {
		for name, d := range map[string]time.Duration{"six days": 6 * day, "yesterday": day, "read again": 6 * day} {
			if err := s.Put(k, key(name), []byte(name)); err != nil {
				t.Fatal(err)
			}
			path := s.path(k, key(name))
			age(t, path, d)
			if name != "six days" {
				keep(path)
			}
		}
		if b, ok := s.Get(k, key("read again")); !ok || string(b) != "read again" {
			t.Fatalf("%s: %q, %v", k.name, b, ok)
		}
	}
	for _, k := range dirKinds {
		age(t, putDir(t, k, dir, strings.Repeat("0", k.digits)), 6*day)
		yesterday := putDir(t, k, dir, strings.Repeat("1", k.digits))
		age(t, yesterday, day)
		again := putDir(t, k, dir, strings.Repeat("2", k.digits))
		age(t, again, 6*day)
		if !UseDir(again, "done") {
			t.Fatal("an entry was not found")
		}
		for _, f := range []string{"a", "b", "done"} {
			keep(filepath.Join(yesterday, f))
			keep(filepath.Join(again, f))
		}
		keep(filepath.Join(k.In(dir), lockFile))
	}

	// What a killed run left behind goes. Files of others stay, however close
	// their names are to an entry's.
	hash := key("other").String()
	for path, stays := range map[string]bool{
		"pkg/ab/.tmp-123":                          false,
		"cgo/.tmp-123/a":                           false,
		"worker/.gone-123/a":                       false,
		"worker/.gone-notes/a":                     true,
		"notes.txt":                                true,
		"pkg/notes.txt":                            true,
		"pkg/ab/notes.txt":                         true,
		"pkg/ab/.tmp-notes":                        true,
		"pkg/zz/" + hash:                           true,
		"pkg/" + hash[:2] + "/" + hash + ".txt":    true,
		"pkg/ab/" + hash:                           true, // not where its name belongs
		"other/" + hash[:2] + "/" + hash:           true,
		"worker/notes/a":                           true,
		"worker/" + strings.Repeat("A", 32) + "/a": true,
		"cgo/notes":                                true,
	} {
		path = filepath.Join(dir, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		age(t, path, 60*day)
		age(t, filepath.Dir(path), 60*day)
		if stays {
			keep(path)
		}
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "file"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(Cgo.In(dir), strings.Repeat("4", 32))
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	keep(link)
	age(t, outside, 60*day)

	kept = append(kept, trimFile)
	slices.Sort(kept)
	Trim(dir, time.Minute)
	if got := files(t, dir); !slices.Equal(got, kept) {
		t.Errorf("left:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(kept, "\n"))
	}
	if got := files(t, outside); len(got) != 1 {
		t.Error("removed a file behind a symbolic link")
	}
}

// Links and pipes are not golyze's. It follows none, whoever put them there.
func TestTrimLinks(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	hash := key("other").String()
	name := strings.Repeat("0", 32)
	for _, path := range []string{"shards/" + hash[:2] + "/" + hash, hash[:2] + "/" + hash, "dirs/" + name + "/file", "state"} {
		path = filepath.Join(outside, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("mine"), 0o644); err != nil {
			t.Fatal(err)
		}
		age(t, path, 60*day)
		age(t, filepath.Dir(path), 60*day)
	}
	if err := os.Mkdir(filepath.Join(dir, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	for link, to := range map[string]string{"run": "shards", "pkg/" + hash[:2]: hash[:2], "worker": "dirs", "_cgo": "dirs"} {
		if err := os.Symlink(filepath.Join(outside, to), filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	want := files(t, outside)
	Trim(dir, time.Minute)
	Worker.KeepLast(dir, "", 1)
	if got := files(t, outside); !slices.Equal(got, want) {
		t.Errorf("left outside of the cache: %q, want %q", got, want)
	}
	state := filepath.Join(dir, trimFile)
	if err := os.Remove(state); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "state"), state); err != nil {
		t.Fatal(err)
	}
	Trim(dir, time.Minute)
	if err := os.Remove(state); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(outside, "state"), state); err != nil {
		t.Fatal(err)
	}
	Trim(dir, time.Minute)
	if b, err := os.ReadFile(filepath.Join(outside, "state")); err != nil || string(b) != "mine" {
		t.Errorf("the file behind the link holds %q, %v", b, err)
	}
}

func TestTrimOnceADay(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	put := func() string {
		if err := s.Put(Run, key("k"), nil); err != nil {
			t.Fatal(err)
		}
		age(t, s.path(Run, key("k")), 6*day)
		return s.path(Run, key("k"))
	}
	gone := func(path string) bool {
		_, err := os.Stat(path)
		return err != nil
	}
	path := put()
	if Trim(dir, time.Minute); !gone(path) {
		t.Error("the first call removed nothing")
	}
	put()
	age(t, filepath.Join(dir, trimFile), 23*time.Hour)
	if Trim(dir, time.Minute); gone(path) {
		t.Error("removed again within a day")
	}
	age(t, filepath.Join(dir, trimFile), 25*time.Hour)
	if Trim(dir, time.Minute); !gone(path) {
		t.Error("not removed after a day")
	}
	// A clock that was wrong must not stop the removal until it is right.
	put()
	age(t, filepath.Join(dir, trimFile), -30*day)
	if Trim(dir, time.Minute); !gone(path) {
		t.Error("not removed after a time in the future")
	}
}

// Without time to finish, each call still gets further.
func TestTrimGoesOn(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	state := func() int64 {
		fi, err := os.Stat(filepath.Join(dir, trimFile))
		if err != nil {
			t.Fatal(err)
		}
		return fi.Size()
	}
	// Looking through a large cache takes time too, where nothing is old.
	for _, k := range kinds {
		if err := s.Put(k, key("new"), nil); err != nil {
			t.Fatal(err)
		}
	}
	if Trim(dir, 0); state() == 0 {
		t.Error("looked at everything in a call without time")
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	for _, k := range kinds {
		for i := range 20 {
			if err := s.Put(k, key(string(rune('a'+i))), nil); err != nil {
				t.Fatal(err)
			}
			age(t, s.path(k, key(string(rune('a'+i)))), 6*day)
		}
	}
	for _, k := range dirKinds {
		for _, digit := range []string{"0", "1", "2"} {
			age(t, putDir(t, k, dir, strings.Repeat(digit, k.digits)), 6*day)
		}
	}
	calls := 0
	for {
		calls++
		Trim(dir, 0)
		if state() == 0 {
			break
		}
		if calls > 1000 {
			t.Fatal("never finished")
		}
	}
	if calls < 100 {
		t.Errorf("%d calls: the budget was not kept", calls)
	}
	if got := files(t, dir); !slices.Equal(got, []string{"_cgo/lock", "cgo/lock", "changed/lock", trimFile, "objects/lock", "worker/lock"}) {
		t.Errorf("left: %q", got)
	}
}

// Once UseDir has found an entry, all of its files are there to read, also
// when it is old and another run removes old entries at that moment.
func TestUseDirWhileTrimming(t *testing.T) {
	dir := t.TempDir()
	name := strings.Repeat("0", 32)
	found := 0
	for i := range 1000 {
		path := putDir(t, Cgo, dir, name)
		age(t, path, 6*day)
		var wg sync.WaitGroup
		for range 2 {
			wg.Go(func() {
				trimmer{before: time.Now().Add(-maxAge), deadline: time.Now().Add(time.Minute)}.trim(dir, "_cgo")
			})
		}
		// Hits the removal at a different point each time.
		for start := time.Now(); time.Since(start) < time.Duration(i%200)*time.Microsecond; {
		}
		used := UseDir(path, "done")
		wg.Wait()
		if !used {
			continue
		}
		found++
		for _, f := range []string{"a", "b", "done"} {
			if _, err := os.Stat(filepath.Join(path, f)); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Logf("found the entry %d times", found)
}

func TestKeepLast(t *testing.T) {
	dir := t.TempDir()
	names := make([]string, 6)
	for i := range names {
		names[i] = strings.Repeat(string(rune('0'+i)), 32)
		age(t, putDir(t, Worker, dir, names[i]), time.Duration(10-i)*time.Hour)
	}
	if err := os.Mkdir(filepath.Join(Worker.In(dir), "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !UseDir(filepath.Join(Worker.In(dir), names[0]), "done") {
		t.Fatal("an entry was not found")
	}
	left := func() (out []string) {
		entries, err := os.ReadDir(Worker.In(dir))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.IsDir() {
				out = append(out, e.Name())
			}
		}
		return out
	}
	Worker.KeepLast(dir, names[5], 10)
	if got := left(); len(got) != 7 {
		t.Errorf("removed some below the limit: %q", got)
	}
	var held []*os.File
	for range 2 { // by two runs at a time
		f, ok := HoldDir(filepath.Join(Worker.In(dir), names[2]), "done")
		if !ok || f == nil {
			t.Fatal("an entry was not held")
		}
		held = append(held, f)
	}
	_ = held[0].Close()
	age(t, filepath.Join(Worker.In(dir), names[2]), 20*day)
	// The one just stored counts, wherever its time puts it. One that is held
	// stays, but does not keep the others.
	start := time.Now()
	Worker.KeepLast(dir, names[1], 3)
	if got := left(); !slices.Equal(got, []string{names[0], names[1], names[2], names[5], "notes"}) {
		t.Errorf("left: %q", got)
	}
	if took := time.Since(start); took > lockWait/2 {
		t.Errorf("waited %v for the one that is held", took)
	}
	_ = held[1].Close()
	Worker.KeepLast(dir, names[1], 3)
	if got := left(); !slices.Equal(got, []string{names[0], names[1], names[5], "notes"}) {
		t.Errorf("left: %q", got)
	}
}

// A run that is about to take an entry holds the lock of the kind, and Trim cannot tell
// which one it takes.
func TestTrimWhileAnEntryIsTaken(t *testing.T) {
	dir := t.TempDir()
	entry := putDir(t, Worker, dir, strings.Repeat("0", 32))
	age(t, entry, 6*day)
	taking, err := lock(filepath.Join(Worker.In(dir), lockFile), false, 0)
	if err != nil {
		t.Fatal(err)
	}
	if Trim(dir, time.Minute); !isDir(entry) {
		t.Error("removed an entry that a run was about to use")
	}
	_ = taking.Close()
	if Trim(dir, time.Minute); isDir(entry) {
		t.Error("the next call did not go on with the entries that it could not look at")
	}
}

// Old directories go in as many calls as it takes, like files.
func TestTrimDirsInTime(t *testing.T) {
	dir := t.TempDir()
	for i := range 40 {
		age(t, putDir(t, Cgo, dir, fmt.Sprintf("%032x", i)), 6*day)
	}
	trimmer{before: time.Now().Add(-maxAge), deadline: time.Now()}.trim(dir, "_cgo")
	entries, err := os.ReadDir(Cgo.In(dir))
	if err != nil {
		t.Fatal(err)
	}
	untouched := 0
	for _, e := range entries {
		if isHex(e.Name(), 32) {
			untouched++
		}
	}
	if untouched != 39 {
		t.Errorf("%d of 40 are left in place after the deadline, want 39", untouched)
	}
}

// A copy of a repository is too large to delete in one run, holds links to the
// user's files, and is in use for as long as its lock is held.
func TestTrimChanged(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "file"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(Changed.In(dir), strings.Repeat("0", Changed.digits))
	if err := MakeDir(entry); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(entry); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("%v, %v", fi, err)
	}
	for i := range 30 {
		sub := filepath.Join(entry, "root", fmt.Sprint(i%3), fmt.Sprint(i))
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sub, "f.go"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(sub, "link")); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(entry, "root", ".gitignore", "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(entry, ".gitignore"), []byte("*\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	held, err := lock(filepath.Join(entry, lockFile), true, 0)
	if err != nil {
		t.Fatal(err)
	}
	all := files(t, entry)
	age(t, entry, 6*day)
	Trim(dir, time.Minute)
	if got := files(t, entry); !slices.Equal(got, all) {
		t.Fatalf("a copy in use lost files: %q", got)
	}
	_ = held.Close()
	if err := MakeDir(entry); err != nil { // the next run, which has not locked it yet
		t.Fatal(err)
	}
	trim := func() bool {
		return trimmer{before: time.Now().Add(-maxAge), deadline: time.Now()}.trim(dir, Changed.name)
	}
	if !trim() || !slices.Equal(files(t, entry), all) {
		t.Fatal("a copy lost files that a run is about to use")
	}
	age(t, entry, 6*day)
	calls := 1
	for ; !trim(); calls++ {
		left := files(t, Changed.In(dir))
		if len(left) > 1 && !slices.ContainsFunc(left, func(f string) bool { return strings.HasSuffix(f, "/.gitignore") }) {
			t.Fatalf("git sees what is left: %q", left)
		}
		if calls > 1000 {
			t.Fatal("never finished")
		}
	}
	if calls < 60 {
		t.Errorf("%d calls for 60 files: the deadline was not kept", calls)
	}
	if got := files(t, Changed.In(dir)); !slices.Equal(got, []string{lockFile}) {
		t.Errorf("left: %q", got)
	}
	if got := files(t, outside); len(got) != 1 {
		t.Error("removed a file behind a symbolic link")
	}
}

// A build that was killed leaves up to a whole binary, which counts for none.
func TestKeepLastRemovesWhatWasLeft(t *testing.T) {
	dir := t.TempDir()
	root := Worker.In(dir)
	stored := putDir(t, Worker, dir, strings.Repeat("0", 32))
	for _, name := range []string{".tmp-1", ".gone-1", ".tmp-notes"} {
		if err := os.MkdirAll(filepath.Join(root, name, "sub"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	building, held, err := MkdirHeld(root)
	if err != nil || held == nil {
		t.Fatalf("%v, %v", held, err)
	}
	there := func(path string) bool {
		_, err := os.Stat(path)
		return err == nil
	}
	Worker.KeepLast(dir, "", 2)
	if there(filepath.Join(root, ".tmp-1")) || there(filepath.Join(root, ".gone-1")) {
		t.Error("what killed runs left is still there")
	}
	if !there(building) || !there(stored) || !there(filepath.Join(root, ".tmp-notes")) {
		t.Error("removed a build that goes on, the last binary or a directory of others")
	}
	_ = held.Close()
	if Worker.KeepLast(dir, "", 2); there(building) {
		t.Error("a build that has ended is still there")
	}
}

// Reading a large directory to its end takes longer than a call may.
func TestTrimLargeDirectory(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(Changed.In(dir), strings.Repeat("0", Changed.digits))
	const n = 5000
	if err := os.MkdirAll(entry, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := range n {
		if err := os.WriteFile(filepath.Join(entry, fmt.Sprint(i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	age(t, entry, 6*day)
	trimmer{before: time.Now().Add(-maxAge), deadline: time.Now()}.trim(dir, Changed.name) // renames it
	start := time.Now()
	trimmer{before: start.Add(-maxAge), deadline: start}.trim(dir, Changed.name)
	first := time.Since(start)
	if left := len(files(t, dir)); left != n { // and the kind's lock
		t.Errorf("%d files are left, want all but one", left)
	}
	start = time.Now()
	if !(trimmer{before: start.Add(-maxAge), deadline: start.Add(time.Minute)}).trim(dir, Changed.name) {
		t.Error("not finished")
	}
	if got := files(t, dir); len(got) != 1 {
		t.Errorf("%d files are left", len(got))
	}
	if all := time.Since(start); first > all/4 {
		t.Errorf("one file took %v, all of them %v", first, all)
	}
}

func TestWithoutPermission(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root may do everything")
	}
	dir := t.TempDir()
	// The lock of another user, in a cache that several use.
	entry := putDir(t, Worker, dir, strings.Repeat("0", 32))
	if err := os.WriteFile(filepath.Join(entry, lockFile), nil, 0o444); err != nil {
		t.Fatal(err)
	}
	kind := filepath.Join(Worker.In(dir), lockFile)
	for _, mode := range []os.FileMode{0o644, 0o444} {
		if err := os.WriteFile(kind, nil, mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(kind, mode); err != nil {
			t.Fatal(err)
		}
		if Worker.KeepLast(dir, "", 1); len(files(t, Worker.In(dir))) != 5 {
			t.Fatalf("removed an entry without knowing whether it is in use, with a lock of mode %v", mode)
		}
	}
	if err := os.Chmod(kind, 0o644); err != nil {
		t.Fatal(err)
	}
	// What cannot be deleted stays hidden from git.
	entry = putDir(t, Changed, dir, strings.Repeat("0", Changed.digits))
	locked := filepath.Join(entry, "root", "locked")
	if err := os.MkdirAll(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{filepath.Join(entry, ".gitignore"), filepath.Join(locked, "f.go")} {
		if err := os.WriteFile(name, []byte("*\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		paths, _ := filepath.Glob(filepath.Join(Changed.In(dir), "*", "root", "locked"))
		for _, p := range paths {
			_ = os.Chmod(p, 0o755)
		}
	})
	age(t, entry, 6*day)
	Trim(dir, time.Minute)
	var left []string
	for _, f := range files(t, Changed.In(dir)) {
		if _, rest, ok := strings.Cut(f, "/"); ok {
			left = append(left, rest)
		}
	}
	if !slices.Equal(left, []string{".gitignore", "root/locked/f.go"}) {
		t.Errorf("left %q", left)
	}
}

func TestDefaultDirIsAbsolute(t *testing.T) {
	t.Chdir(t.TempDir())
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOLYZE_CACHE", "c/d")
	if got, want := DefaultDir(), filepath.Join(wd, "c", "d"); got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

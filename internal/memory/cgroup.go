package memory

import (
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
)

// linuxMemory reads, from the root of a file system, the memory of a Linux machine and
// the lowest limit of the cgroups that this process is in, 0 for none. known is false
// when it cannot tell one of them.
func linuxMemory(root fs.FS) (total, cgroup int64, known bool) {
	info, err := fs.ReadFile(root, "proc/meminfo")
	if err != nil {
		return 0, 0, false
	}
	for line := range strings.Lines(string(info)) {
		if f := strings.Fields(line); len(f) == 3 && f[0] == "MemTotal:" {
			kb, _ := strconv.ParseInt(f[1], 10, 64)
			total = kb << 10
		}
	}
	dir, name, ok := memoryCgroup(root)
	if total <= 0 || !ok {
		return 0, 0, false
	}
	for _, d := range dir {
		data, err := fs.ReadFile(root, path.Join(d, name))
		if err != nil {
			continue // the root of all cgroups has none
		}
		// "max", or a number that no machine has, is no limit.
		if n, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64); err == nil && n > 0 && n < total && (cgroup == 0 || n < cgroup) {
			cgroup = n
		}
	}
	return total, cgroup, true
}

// memoryCgroup returns the directories of the cgroups that this process is in, from its
// own up, and the name of the file with the limit.
func memoryCgroup(root fs.FS) (dirs []string, name string, ok bool) {
	groups, err := fs.ReadFile(root, "proc/self/cgroup")
	if err != nil {
		return nil, "", false
	}
	// In version 1 the memory controller has a hierarchy of its own, and version 2 can
	// be there beside it.
	group, kind := "", ""
	for line := range strings.Lines(string(groups)) {
		f := strings.SplitN(strings.TrimSpace(line), ":", 3)
		switch {
		case len(f) != 3:
		case slices.Contains(strings.Split(f[1], ","), "memory"):
			group, kind = f[2], "cgroup"
		case f[0] == "0" && f[1] == "" && kind == "":
			group, kind = f[2], "cgroup2"
		}
	}
	mounts, err := fs.ReadFile(root, "proc/self/mountinfo")
	if err != nil || kind == "" {
		return nil, "", false
	}
	for line := range strings.Lines(string(mounts)) {
		before, after, _ := strings.Cut(line, " - ")
		at, of := strings.Fields(before), strings.Fields(after)
		if len(at) < 5 || len(of) < 3 || of[0] != kind || kind == "cgroup" && !slices.Contains(strings.Split(of[2], ","), "memory") {
			continue
		}
		mount := path.Clean(strings.TrimPrefix(at[4], "/"))
		if fi, err := fs.Stat(root, mount); err != nil || !fi.IsDir() {
			return nil, "", false
		}
		// A container can see its cgroup at the mount, and the path that it has outside.
		rel, below := strings.CutPrefix(group, strings.TrimSuffix(at[3], "/")+"/")
		if !below || !fs.ValidPath(path.Join(mount, rel)) {
			rel = "."
		}
		for d := path.Join(mount, rel); ; d = path.Dir(d) {
			if dirs = append(dirs, d); d == mount || d == "." {
				break
			}
		}
		if kind == "cgroup" {
			return dirs, "memory.limit_in_bytes", true
		}
		return dirs, "memory.max", true
	}
	return nil, "", false
}

package load

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestHeadersFromText(t *testing.T) {
	root := t.TempDir()
	dir, local, system := filepath.Join(root, "p"), filepath.Join(root, "local"), filepath.Join(root, "system")
	writeFiles(t, root, map[string]string{
		"p/own.h":                       "#include <stdarg.h>\n** should #include this file\n# include \"nested.h\"\n",
		"p/nested.h":                    "",
		"p/far.h":                       "#include <far.h>\n",
		"p/sub/s.h":                     "",
		"local/far.h":                   "",
		"local/x86_64-linux-gnu/deep.h": "",
		"system/lib.h":                  "",

		"system/x86_64-linux-gnu/lib.h": "",
		"p/bom.h":                       "\uFEFF#include <far.h>\n",
	})
	for _, h := range []string{"own.h", "nested.h", "far.h", "bom.h"} {
		b, err := os.ReadFile(filepath.Join(dir, h))
		if err != nil {
			t.Fatal(err)
		}
		writeAged(t, filepath.Join(dir, h), string(b), time.Hour)
	}
	writeAged(t, filepath.Join(system, "x86_64-linux-gnu", "lib.h"), "", time.Hour)
	writeAged(t, filepath.Join(system, "lib.h"), "", time.Hour)
	oldLocal, oldSystem := localInclude, systemInclude
	localInclude, systemInclude = local, system
	t.Cleanup(func() { localInclude, systemInclude = oldLocal, oldSystem })
	p := &Package{Dir: dir, OtherFiles: []string{filepath.Join(dir, "own.h"), filepath.Join(dir, "nested.h"), filepath.Join(dir, "far.h"), filepath.Join(dir, "bom.h")}}
	for _, tc := range []struct {
		preamble string
		flags    []string
		env      string
		cc       string
		told     bool
	}{
		{preamble: "#include \"own.h\"\n#include <lib.h>\n#include <absent.h>\n", told: true},
		{preamble: "#include <lib.h>\n", flags: []string{"-DA=1", "-std=gnu99", "-O2", "-g", "-I" + dir}, told: true},
		{preamble: "#include <far.h>\n"},
		{preamble: "#include \"far.h\"\n"},
		{preamble: "#include <deep.h>\n"},
		{preamble: "#include \"sub/s.h\"\n"},
		{preamble: "#include \"../p/own.h\"\n"},
		{preamble: "#include HEADER\n"},
		{preamble: "#include_next <lib.h>\n"},
		{preamble: "/* c */ #include <far.h>\n"},
		{preamble: "#/* c */include <lib.h>\n"},
		{preamble: "%:include <lib.h>\n"},
		{preamble: "#inc\\\nlude <far.h>\n"},
		{preamble: "#inc\\ \nlude <far.h>\n"},
		{preamble: "#inc\\ \t \nlude <far.h>\n"},
		{preamble: "\f#include <far.h>\n"},
		{preamble: "int x;\r#include <far.h>\n"},
		{preamble: "#include \"bom.h\"\n"},
		{flags: []string{"-I" + local}},
		{flags: []string{"-isystem", local}},
		{flags: []string{"-include", "x.h"}},
		{flags: []string{"-Wp,-I" + local}},
		{env: "CPATH=" + local},
		{env: "NIX_CFLAGS_COMPILE=-I" + local},
		{cc: "ccache gcc"},
	} {
		cc := tc.cc
		if cc == "" {
			cc = "cc"
		}
		g := &Graph{GoEnv: map[string]string{"CC": cc}}
		scan, told := headersFromText(g, Options{Env: []string{"PATH=" + os.Getenv("PATH"), tc.env}}, p, tc.flags, []string{tc.preamble}, time.Now())
		if told != tc.told {
			t.Errorf("%q %q %q %q: told %v, want %v", tc.preamble, tc.flags, tc.env, tc.cc, told, tc.told)
		}
		if told {
			var named []string
			for _, h := range scan.headers {
				named = append(named, h.Path)
			}
			if !scan.ok || scan.goMayBeOlder || !slices.Equal(named, []string{filepath.Join(system, "lib.h"), filepath.Join(system, "x86_64-linux-gnu", "lib.h")}) {
				t.Errorf("%q: %+v", tc.preamble, scan)
			}
		}
	}
}

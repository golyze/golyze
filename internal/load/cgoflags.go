package load

import (
	"fmt"
	gobuild "go/build"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// The flags below are those of cmd/go/internal/work/security.go, which is
// Copyright 2018 The Go Authors, under the BSD license of the Go standard
// library. TestCgoFlagsMatchGo compares them with the installed Go.

// cgoFlags are the C compiler flags that the go command allows in a #cgo
// line. Others can make the compiler load code or write files.
var cgoFlags = []string{
	`-D([A-Za-z_][A-Za-z0-9_]*)(=[^@\-]*)?`,
	`-U([A-Za-z_][A-Za-z0-9_]*)`,
	`-F([^@\-].*)`,
	`-I([^@\-].*)`,
	`-O`,
	`-O([^@\-].*)`,
	`-W`,
	`-W([^@,]+)`,
	`-Wa,-mbig-obj`,
	`-Wp,-D([A-Za-z_][A-Za-z0-9_]*)(=[^@,\-]*)?`,
	`-Wp,-U([A-Za-z_][A-Za-z0-9_]*)`,
	`-ansi`,
	`-f(no-)?asynchronous-unwind-tables`,
	`-f(no-)?blocks`,
	`-f(no-)builtin-[a-zA-Z0-9_]*`,
	`-f(no-)?common`,
	`-f(no-)?constant-cfstrings`,
	`-fdebug-prefix-map=([^@]+)=([^@]+)`,
	`-fdiagnostics-show-note-include-stack`,
	`-ffile-prefix-map=([^@]+)=([^@]+)`,
	`-fno-canonical-system-headers`,
	`-f(no-)?eliminate-unused-debug-types`,
	`-f(no-)?exceptions`,
	`-f(no-)?fast-math`,
	`-f(no-)?inline-functions`,
	`-finput-charset=([^@\-].*)`,
	`-f(no-)?fat-lto-objects`,
	`-f(no-)?keep-inline-dllexport`,
	`-f(no-)?lto`,
	`-fmacro-backtrace-limit=(.+)`,
	`-fmessage-length=(.+)`,
	`-f(no-)?modules`,
	`-f(no-)?objc-arc`,
	`-f(no-)?objc-nonfragile-abi`,
	`-f(no-)?objc-legacy-dispatch`,
	`-f(no-)?omit-frame-pointer`,
	`-f(no-)?openmp(-simd)?`,
	`-f(no-)?permissive`,
	`-f(no-)?(pic|PIC|pie|PIE)`,
	`-f(no-)?plt`,
	`-f(no-)?rtti`,
	`-f(no-)?split-stack`,
	`-f(no-)?stack-(.+)`,
	`-f(no-)?strict-aliasing`,
	`-f(un)signed-char`,
	`-f(no-)?use-linker-plugin`,
	`-f(no-)?visibility-inlines-hidden`,
	`-fsanitize=([^@\-].*)`,
	`-fsanitize-undefined-strip-path-components=(-)?[0-9]+`,
	`-ftemplate-depth-(.+)`,
	`-ftls-model=(global-dynamic|local-dynamic|initial-exec|local-exec)`,
	`-fvisibility=(.+)`,
	`-g([^@\-].*)?`,
	`-m32`,
	`-m64`,
	`-m(abi|arch|cpu|fpu|simd|tls-dialect|tune)=([^@\-].*)`,
	`-m(no-)?v?aes`,
	`-marm`,
	`-mcmodel=[0-9a-z-]+`,
	`-mfloat-abi=([^@\-].*)`,
	`-m(soft|single|double)-float`,
	`-mfpmath=[0-9a-z,+]*`,
	`-m(no-)?avx[0-9a-z.]*`,
	`-m(no-)?ms-bitfields`,
	`-m(no-)?stack-(.+)`,
	`-mmacosx-(.+)`,
	`-m(no-)?relax`,
	`-m(no-)?strict-align`,
	`-m(no-)?(lsx|lasx|frecipe|div32|lam-bh|lamcas|ld-seq-sa)`,
	`-mios-simulator-version-min=(.+)`,
	`-miphoneos-version-min=(.+)`,
	`-mlarge-data-threshold=[0-9]+`,
	`-mtvos-simulator-version-min=(.+)`,
	`-mtvos-version-min=(.+)`,
	`-mwatchos-simulator-version-min=(.+)`,
	`-mwatchos-version-min=(.+)`,
	`-mnop-fun-dllimport`,
	`-m(no-)?sse[0-9.]*`,
	`-m(no-)?ssse3`,
	`-mthumb(-interwork)?`,
	`-mthreads`,
	`-mwindows`,
	`-no-canonical-prefixes`,
	`--param=ssp-buffer-size=[0-9]*`,
	`-pedantic(-errors)?`,
	`-pipe`,
	`-pthread`,
	`--static`,
	`-?-std=([^@\-].*)`,
	`-?-stdlib=([^@\-].*)`,
	`-w`,
	`-x(c|c-header|cpp-output|c\+\+|c\+\+-header|c\+\+-cpp-output|objective-c|objective-c-header|objective-c-cpp-output|objective-c\+\+|objective-c\+\+-header|objective-c\+\+-cpp-output|assembler|assembler-with-cpp)`,
	`-v`,
}

// cgoFlagsRefused are flags that a pattern of cgoFlags matches and the go
// command refuses all the same.
var cgoFlagsRefused = []string{
	`-gen-.*`,
	`-gnat.*`,
}

// cgoFlagsWithArg may have their argument in the next one.
var cgoFlagsWithArg = []string{
	"-arch",
	"-D",
	"-U",
	"-I",
	"-F",
	"-framework",
	"-include",
	"-isysroot",
	"-isystem",
	"-x",
}

var cgoLanguage = regexp.MustCompile(`^(c|c-header|cpp-output|c\+\+|c\+\+-header|c\+\+-cpp-output|objective-c|objective-c-header|objective-c-cpp-output|objective-c\+\+|objective-c\+\+-header|objective-c\+\+-cpp-output|assembler|assembler-with-cpp)$`)

var cgoFlagPatterns = sync.OnceValue(func() (p struct{ allowed, refused []*regexp.Regexp }) {
	for _, s := range cgoFlags {
		p.allowed = append(p.allowed, regexp.MustCompile(s))
	}
	for _, s := range cgoFlagsRefused {
		p.refused = append(p.refused, regexp.MustCompile(s))
	}
	return p
})

// allowsCgoFlags tells whether the go command surely allows the flags. It
// knows neither CGO_CFLAGS_ALLOW nor the rare forms of the go command, so
// flags it does not allow are for the go command to judge.
func allowsCgoFlags(flags []string) bool {
	patterns := cgoFlagPatterns()
	for i := 0; i < len(flags); i++ {
		// Not anchored patterns: the go command compares the first match
		// with the flag, which refuses some that ^(?:...)$ would allow.
		whole := func(re *regexp.Regexp) bool { return re.FindString(flags[i]) == flags[i] }
		switch {
		case slices.ContainsFunc(patterns.refused, whole):
			return false
		case slices.ContainsFunc(patterns.allowed, whole):
		case !slices.Contains(cgoFlagsWithArg, flags[i]) || i+1 == len(flags):
			return false
		case flags[i] == "-x" && !cgoLanguage.MatchString(flags[i+1]), !safeArg(flags[i+1]):
			return false
		default:
			i++
		}
	}
	return true
}

// allowsPkgConfig tells whether the go command surely allows the arguments
// of a #cgo pkg-config line. It refuses names that are paths, since a .pc
// file of the repository could hold any flag, and it allows some options,
// which are left to it.
func allowsPkgConfig(names []string) bool {
	return !slices.ContainsFunc(names, func(name string) bool {
		return !safeArg(name) || !utf8.ValidString(name) || strings.Contains(name, "..") ||
			strings.ContainsFunc(name, func(r rune) bool { return strings.ContainsRune(`/\:,<>=!`, r) || unicode.IsSpace(r) }) ||
			strings.HasSuffix(strings.ToLower(name), ".pc")
	})
}

// pkgConfigFlags splits the output of pkg-config, and reports false when the
// go command may refuse it or split it in another way.
func pkgConfigFlags(out string) ([]string, bool) {
	flags := strings.Fields(out)
	return flags, !strings.ContainsAny(out, "\"'`\\|&;<>()$") && allowsCgoFlags(flags)
}

// CheckCgo returns an error for a package that uses cgo with flags that the
// go command may refuse. The source importer of go/importer gives the flags
// that go/build reads to the C compiler without a check. It does not know
// CGO_CFLAGS_ALLOW and the like either. A flag that only the user allows is
// refused, and with CGO_CFLAGS_DISALLOW or CGO_CPPFLAGS_DISALLOW set, every package
// that uses cgo is refused.
func CheckCgo(p *gobuild.Package) error {
	if p.Goroot || len(p.CgoFiles) == 0 {
		return nil
	}
	// Asked of the go command, since go env -w sets them too.
	disallowed, err := exec.Command("go", "env", "CGO_CFLAGS_DISALLOW", "CGO_CPPFLAGS_DISALLOW").Output()
	if err != nil {
		return fmt.Errorf("cgo %s: go env: %w", p.ImportPath, err)
	}
	ok := strings.TrimSpace(string(disallowed)) == "" && allowsCgoFlags(p.CgoCPPFLAGS) && allowsCgoFlags(p.CgoCFLAGS) && allowsPkgConfig(p.CgoPkgConfig) &&
		!slices.ContainsFunc(p.CgoFiles, func(name string) bool { return !safeArg(name) })
	if ok && len(p.CgoPkgConfig) > 0 {
		out, err := exec.Command("pkg-config", append([]string{"--cflags", "--"}, p.CgoPkgConfig...)...).Output()
		if err != nil {
			return fmt.Errorf("cgo %s: pkg-config: %w", p.ImportPath, err)
		}
		_, ok = pkgConfigFlags(string(out))
	}
	if !ok {
		return fmt.Errorf("cgo %s: a #cgo line has a flag that the go command may refuse (see https://go.dev/s/invalidflag)", p.ImportPath)
	}
	return nil
}

// safeArg is SafeArg of cmd/go/internal/load: an argument that no program
// takes for an option or for a file of options.
func safeArg(arg string) bool {
	if arg == "" {
		return false
	}
	c := arg[0]
	return '0' <= c && c <= '9' || 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' || c == '.' || c == '_' || c == '/' || c >= utf8.RuneSelf
}

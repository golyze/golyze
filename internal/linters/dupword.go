package linters

import "github.com/Abirdcfly/dupword"

func init() { register(dupwordLinter()) }

func dupwordLinter() *Linter {
	a := dupword.NewAnalyzer()
	l := &Linter{Name: "dupword"}
	l.Checks = []*Check{{Name: "duplicate-word", Analyzer: a, Default: true, Doc: "Report duplicate words in the source code."}}
	l.Declare = sameOptions(l, func() []Option {
		// golangci-lint names the option keywords; the analyzer's flag is
		// keyword. The flag adds to what it holds, and keywords, set after
		// keyword, replaces it.
		keywords := listFlagOption("keywords", &a.Flags, "keyword")
		set := keywords.Set
		keywords.Set = func(v any) error {
			keywords.Reset()
			return set(v)
		}
		return []Option{
			FlagOption("comments-only", &a.Flags, "comments-only"),
			listFlagOption("ignore", &a.Flags, "ignore"),
			listFlagOption("keyword", &a.Flags, "keyword"),
			keywords,
			FlagOption("skip-raw-strings", &a.Flags, "skip-raw-strings"),
		}
	})
	return l
}

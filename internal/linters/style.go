package linters

import "strings"

// styleRules lists, by linter, the checks that are about style, which golyze rule
// demote can lower. A finding of one is only about layout, naming, comments, the size
// of code, or the choice between forms that do the same: leaving it can never leave a
// bug, a vulnerability or a performance problem. A check in doubt is not listed.
var styleRules = map[string][]string{
	// Layout.
	"decorder":                 {"dec-num", "dec-order", "init-func-first"},
	"embeddedstructfieldcheck": {"empty-line", "misplaced-embedded-field"},
	"funcorder":                {"constructor", "function", "struct-method"},
	"grouper":                  {"declaration-grouping"},
	"lll":                      {"long-line"},
	"nlreturn":                 {"missing-newline"},
	"tagalign":                 {"tag-alignment"},
	"whitespace":               {"unnecessary-newline"},
	"wsl":                      {"whitespace"},
	"wsl_v5":                   {"whitespace"},

	// Comments and spelling.
	"dupword":   {"duplicate-word"},
	"godoclint": {"deprecated", "max-len", "no-unused-link", "pkg-doc", "require-doc", "require-pkg-doc", "require-stdlib-doclink", "single-pkg-doc", "start-with-name"},
	"godot":     {"comment-period"},
	"misspell":  {"misspelling"},

	// Names.
	"errname":          {"error-naming"},
	"goprintffuncname": {"printf-func-name"},
	"importas":         {"import-alias"},
	"inamedparam":      {"unnamed-interface-param"},
	"nonamedreturns":   {"named-return"},
	"thelper":          {"b_first", "b_name", "f_first", "f_name", "t_first", "t_name", "tb_first", "tb_name"},
	"varnamelen":       {"short-variable-name"},

	// The size of code.
	"cyclop":         {"high-complexity"},
	"dupl":           {"duplicate-code"},
	"funlen":         {"long-function"},
	"gocognit":       {"high-complexity"},
	"goconst":        {"repeated-string"},
	"gocyclo":        {"high-complexity"},
	"interfacebloat": {"bloated-interface"},
	"maintidx":       {"low-maintainability"},
	"mnd":            {"argument", "assign", "case", "condition", "operation", "return"},
	"nestif":         {"nested-if"},

	// Forms that do the same.
	"copyloopvar":   {"copied-loop-var"},
	"dogsled":       {"blank-identifiers"},
	"intrange":      {"int-range"},
	"nakedret":      {"naked-return"},
	"noinlineerr":   {"inline-error"},
	"unconvert":     {"unnecessary-conversion"},
	"usestdlibvars": {"stdlib-variable"},

	// Linters with rules of several kinds.
	"gocritic": strings.Fields(`
		assignOp boolExprSimplify captLocal commentFormatting commentedOutImport
		defaultCaseOrder docStub dupImport elseif emptyFallthrough emptyStringTest hexLiteral
		httpNoBody ifElseChain initClause methodExprCall nestingReduce newDeref octalLiteral
		paramTypeCombine ptrToRefParam redundantSprint regexpSimplify singleCaseSwitch
		stringConcatSimplify stringsCompare switchTrue todoCommentWithoutDetail
		tooManyResultsChecker typeAssertChain typeDefFirst typeSwitchVar typeUnparen underef
		unlabelStmt unlambda unnamedResult unnecessaryBlock unslice valSwap yodaStyleExpr
	`),
	"revive": strings.Fields(`
		comment-spacings comments-density empty-lines error-naming exported filename-format
		import-alias-naming line-length-limit multiline-if-init package-comments
		package-directory-mismatch package-naming receiver-naming redundant-import-alias
		time-naming unexported-naming var-naming
	`),
	"staticcheck": strings.Fields(`
		S1000 S1001 S1002 S1003 S1004 S1005 S1006 S1007 S1008 S1009 S1010 S1011 S1012 S1016 S1017
		S1018 S1019 S1020 S1021 S1023 S1024 S1025 S1028 S1029 S1030 S1031 S1032 S1033 S1034 S1035
		S1036 S1037 S1038 S1039 ST1000 ST1001 ST1003 ST1005 ST1006 ST1008 ST1011 ST1012
		ST1013 ST1015 ST1016 ST1017 ST1019 ST1020 ST1021 ST1022 ST1023
	`),
}

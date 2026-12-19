package linters

import (
	"fmt"
	"strings"

	goconstAPI "github.com/jgautheron/goconst"
	"golang.org/x/tools/go/analysis"
)

func init() { register(goconstLinter()) }

func goconstLinter() *Linter {
	ignoreStrings := []string(nil)
	matchConstants, ignoreTests, parseNumbers := true, false, false
	minLen, minOccurrences, numberMin, numberMax := 3, 3, 3, 3
	excludeTypes := []string{"Call"}
	findDuplicates, evalConst, ignoreMapKeys, ignoreCalls := false, false, false, true
	ignoreFunctions := []string(nil)

	a := &analysis.Analyzer{
		Name: "goconst",
		Doc:  "Finds repeated strings that could be replaced by a constant",
		Run: func(pass *analysis.Pass) (any, error) {
			cfg := &goconstAPI.Config{
				IgnoreStrings:        ignoreStrings,
				IgnoreTests:          ignoreTests,
				MatchWithConstants:   matchConstants,
				MinStringLength:      minLen,
				MinOccurrences:       minOccurrences,
				ParseNumbers:         parseNumbers,
				NumberMin:            numberMin,
				NumberMax:            numberMax,
				ExcludeTypes:         map[goconstAPI.Type]bool{},
				FindDuplicates:       findDuplicates,
				EvalConstExpressions: evalConst,
				IgnoreFunctions:      ignoreFunctions,
				IgnoreMapKeys:        ignoreMapKeys,
			}
			types := excludeTypes
			// ignore-calls: false is the only way to turn off the default
			// exclusion of calls.
			if !ignoreCalls && len(types) == 1 && strings.EqualFold(types[0], "call") {
				types = nil
			}
			for _, k := range types {
				t, err := goconstType(k)
				if err != nil {
					return nil, err
				}
				cfg.ExcludeTypes[t] = true
			}
			issues, err := goconstAPI.Run(pass.Files, pass.Fset, pass.TypesInfo, cfg)
			if err != nil {
				return nil, err
			}
			for i := range issues {
				is := &issues[i]
				var text string
				switch {
				case is.OccurrencesCount > 0:
					text = fmt.Sprintf("string %s has %d occurrences", cxFormatCode(is.Str), is.OccurrencesCount)
					if is.MatchingConst == "" {
						text += ", make it a constant"
					} else {
						text += fmt.Sprintf(", but such constant %s already exists", cxFormatCode(is.MatchingConst))
					}
				case is.DuplicateConst != "":
					text = fmt.Sprintf("This constant is a duplicate of %s at %s",
						cxFormatCode(is.DuplicateConst), is.DuplicatePos.String())
				default:
					continue
				}
				pass.Report(analysis.Diagnostic{Pos: position(pass, is.Pos.Filename, is.Pos.Offset), Message: text})
			}
			return nil, nil
		},
	}
	l := &Linter{Name: "goconst", Reporter: true}
	l.Checks = []*Check{{Name: "repeated-string", Analyzer: a, Default: true, Doc: "Report repeated strings that could be replaced by a constant."}}
	l.Configure = func(opts map[string]map[string]any) error {
		for name, o := range opts {
			err := setOptions("goconst/"+name, o, map[string]any{
				"ignore-string-values":   &ignoreStrings,
				"match-constant":         &matchConstants,
				"min-len":                &minLen,
				"min-occurrences":        &minOccurrences,
				"numbers":                &parseNumbers,
				"min":                    &numberMin,
				"max":                    &numberMax,
				"exclude-types":          &excludeTypes,
				"find-duplicates":        &findDuplicates,
				"eval-const-expressions": &evalConst,
				"ignore-functions":       &ignoreFunctions,
				"ignore-map-keys":        &ignoreMapKeys,
				"ignore-tests":           &ignoreTests,
				"ignore-calls":           &ignoreCalls,
			})
			if err != nil {
				return err
			}
		}
		return nil
	}
	return l
}

func goconstType(v string) (goconstAPI.Type, error) {
	switch strings.ToLower(v) {
	case "assignment":
		return goconstAPI.Assignment, nil
	case "binary":
		return goconstAPI.Binary, nil
	case "case":
		return goconstAPI.Case, nil
	case "return":
		return goconstAPI.Return, nil
	case "call":
		return goconstAPI.Call, nil
	case "compositelit":
		return goconstAPI.CompositeLit, nil
	}
	return 0, fmt.Errorf("unknown type %s", v)
}

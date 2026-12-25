package linters

import "strings"

// styleRules lists, by linter, the checks that are about style, which golyze rule
// demote can lower. A finding of one is only about layout, naming, comments, the size
// of code, or the choice between forms that do the same: leaving it can never leave a
// bug, a vulnerability or a performance problem. A check in doubt is not listed.
var styleRules = map[string][]string{
	"staticcheck": strings.Fields(`
		S1000 S1001 S1002 S1003 S1004 S1005 S1006 S1007 S1008 S1009 S1010 S1011 S1012 S1016 S1017
		S1018 S1019 S1020 S1021 S1023 S1024 S1025 S1028 S1029 S1030 S1031 S1032 S1033 S1034 S1035
		S1036 S1037 S1038 S1039 ST1000 ST1001 ST1003 ST1005 ST1006 ST1008 ST1011 ST1012
		ST1013 ST1015 ST1016 ST1017 ST1019 ST1020 ST1021 ST1022 ST1023
	`),
}

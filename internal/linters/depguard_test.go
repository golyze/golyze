package linters

import "testing"

func TestDepguardGlob(t *testing.T) {
	for glob, want := range map[string]string{
		"*.go":                    `/r/a\[b\]/*.go`,
		"!*.go":                   `!/r/a\[b\]/*.go`,
		"*/x.go":                  `/r/a\[b\]/*/x.go`,
		"{cmd,internal}/**":       `/r/a\[b\]/{cmd,internal}/**`,
		"{**/a,b}/*.go":           `/r/a\[b\]/{**/a,b}/*.go`,
		"{/a,{**/b,**/c}}/*.go":   `{/a,{**/b,**/c}}/*.go`,
		"internal/*.go":           `/r/a\[b\]/internal/*.go`,
		"./internal/*.go":         `/r/a\[b\]/internal/*.go`,
		"!internal/*.go":          `!/r/a\[b\]/internal/*.go`,
		"${base-path}/x.go":       `/r/a\[b\]/x.go`,
		"!${config-path}/**/*.go": `!/r/a\[b\]/**/*.go`,
		"../x/*.go":               `/r/x/*.go`,
		"**/*_test.go":            `**/*_test.go`,
		"!**/x/*.go":              `!**/x/*.go`,
		"{**/a,**/b}/*.go":        `{**/a,**/b}/*.go`,
		"$test":                   `$test`,
		"!$test":                  `!$test`,
		"/abs/*.go":               `/abs/*.go`,
	} {
		if got := depguardGlob(glob, "/r/a[b]"); got != want {
			t.Errorf("%s: %q, want %q", glob, got, want)
		}
	}
}

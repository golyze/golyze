package linters

import (
	"github.com/ldez/usetesting"
)

func init() { register(usetestingLinter()) }

func usetestingLinter() *Linter {
	a := usetesting.NewAnalyzer()
	keys := map[string]string{
		"context-background": "contextbackground",
		"context-todo":       "contexttodo",
		"os-chdir":           "oschdir",
		"os-mkdir-temp":      "osmkdirtemp",
		"os-setenv":          "ossetenv",
		"os-temp-dir":        "ostempdir",
		"os-create-temp":     "oscreatetemp",
	}
	g6SetFlags(a, map[string]any{
		"contextbackground": false,
		"contexttodo":       false,
		"oschdir":           true,
		"osmkdirtemp":       true,
		"ossetenv":          true,
		"ostempdir":         false,
		"oscreatetemp":      true,
	})
	l := &Linter{Name: "usetesting"}
	l.Checks = []*Check{{Name: "testing-helper", Analyzer: a, Default: true}}
	l.Configure = func(opts map[string]map[string]any) error {
		for name, o := range opts {
			if err := g6FlagOptions("usetesting/"+name, a, o, keys); err != nil {
				return err
			}
		}
		return nil
	}
	return l
}

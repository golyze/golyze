package linters

import (
	"slices"
	"strings"
	"testing"

	gocriticlinter "github.com/go-critic/go-critic/linter"
)

func TestGocriticEmbeddedTable(t *testing.T) {
	if _, err := gocriticInfos(); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, info := range gocriticlinter.GetCheckersInfo() {
		if info.EmbeddedRuleguard {
			got[info.Name] = strings.Join(info.Tags, " ") + "|" + info.Summary
		}
	}
	for _, e := range embeddedGocritic {
		if got[e.name] != e.tags+"|"+e.summary {
			t.Errorf("embedded checker %s: table has %q|%q, library has %q", e.name, e.tags, e.summary, got[e.name])
		}
		delete(got, e.name)
	}
	for name := range got {
		t.Errorf("embedded checker %s is missing from embeddedGocritic", name)
	}
}

func TestGocriticDefaults(t *testing.T) {
	l := Get("gocritic")
	var def []string
	for _, c := range l.Checks {
		if c.Default {
			def = append(def, c.Name)
		}
	}
	for _, want := range []string{"appendAssign", "argOrder", "captLocal", "singleCaseSwitch", "underef"} {
		if !slices.Contains(def, want) {
			t.Errorf("%s should be a default checker", want)
		}
	}
	for _, not := range []string{"hugeParam", "importShadow", "commentedOutCode", "ruleguard"} {
		if slices.Contains(def, not) {
			t.Errorf("%s should not be a default checker", not)
		}
	}
}

func TestGocriticParams(t *testing.T) {
	l := Get("gocritic")
	if err := configure(t, l, map[string]map[string]any{"captLocal": {"paramsonly": false}}); err != nil {
		t.Fatal(err)
	}
	infos, err := gocriticInfos()
	if err != nil {
		t.Fatal(err)
	}
	if v := infos["captLocal"].Params["paramsOnly"].Value; v != false {
		t.Errorf("paramsOnly = %v", v)
	}
	if err := configure(t, l, map[string]map[string]any{"captLocal": {"nope": 1}}); err == nil {
		t.Error("unknown option accepted")
	}
	if err := configure(t, l, map[string]map[string]any{"hugeParam": {"sizeThreshold": "x"}}); err == nil {
		t.Error("wrong type accepted")
	}
	if err := configure(t, l, map[string]map[string]any{"captLocal": {"paramsOnly": true}}); err != nil {
		t.Fatal(err)
	}
}

func TestTrimGoVersion(t *testing.T) {
	for in, want := range map[string]string{"1.22.3": "1.22", "1.22": "1.22", "1.23rc1": "1.23", "": ""} {
		if got := trimGoVersion(in); got != want {
			t.Errorf("trimGoVersion(%q) = %q, want %q", in, got, want)
		}
	}
}

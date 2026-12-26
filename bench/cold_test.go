package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestColdComparesWithAndWithoutPublishedAnalyzers(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	f, err := os.Create(filepath.Join(dir, "samples.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	enc := json.NewEncoder(f)
	for _, s := range []Sample{
		{Repo: "slow", Tool: "golyze", Scenario: scenarioDevCold, WallSec: 2, MaxRSSMB: 1000},
		{Repo: "slow", Tool: "golyze", Scenario: publishedPrefix + scenarioDevCold, WallSec: 5, MaxRSSMB: 3000},
		{Repo: "slow", Tool: "golyze", Scenario: publishedPrefix + scenarioDevCold, WallSec: 90, Error: "exit 2"},
		{Repo: "slow", Tool: "golyze-base", Scenario: publishedPrefix + scenarioDevCold, WallSec: 90},
		{Repo: "fast", Tool: "golyze", Scenario: scenarioDevCold, WallSec: 2, MaxRSSMB: 100},
		{Repo: "fast", Tool: "golyze", Scenario: publishedPrefix + scenarioDevCold, WallSec: 3, MaxRSSMB: 200},
		{Repo: "one", Tool: "golyze", Scenario: publishedPrefix + scenarioDevCold, WallSec: 3},
	} {
		if err := enc.Encode(s); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := coldCmd(dir, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"| slow | 2.00s → 5.00s | 2.50 ✗ | 1000 → 3000 MB |",
		"| fast | 2.00s → 3.00s | 1.50 ✓ | 100 → 200 MB |",
		"Within the target: 1 of 2.",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "| one |") {
		t.Errorf("a repository without both scenarios is listed:\n%s", out.String())
	}
}

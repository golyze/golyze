package main

import (
	"slices"
	"strings"
	"testing"
)

func TestBuildTimeTable(t *testing.T) {
	table, slower := buildTimeTable([]string{"empty", "warm"}, map[string]map[string][]float64{
		"golyze":      {"empty": {90, 62, 61}, "warm": {4, 6, 5}},
		"golyze-base": {"empty": {50, 51, 90}, "warm": {3, 3.5, 9}},
	})
	if !slices.Equal(slower, []string{"warm"}) {
		t.Errorf("slower: %q, want warm", slower)
	}
	for _, row := range []string{"| empty | 51.0s | 62.0s | 1.22 |", "| warm | 3.5s | 5.0s | 1.43 |"} {
		if !strings.Contains(table, row) {
			t.Errorf("no row %q in\n%s", row, table)
		}
	}
}

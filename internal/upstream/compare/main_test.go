package main

import "testing"

func TestPrintable(t *testing.T) {
	if got, want := printable("a\tb\n::error::x\x1b[2J\r"), "a\tb\n| ::error::x\uFFFD[2J\uFFFD"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

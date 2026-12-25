package main

import (
	"testing"

	"example.com/pgo/internal/helper"
	"example.com/pgo/internal/lib"
)

func TestX(t *testing.T) {
	if helper.Name(t, lib.T{}) == "" {
		t.Fatal("empty")
	}
}

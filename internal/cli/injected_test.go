package cli

import "testing"

func TestInjectedA(t *testing.T) { t.Fatal("injected") }

func TestInjectedB(t *testing.T) { t.Fatal("injected") }

func TestInjectedC(t *testing.T) { t.Fatal("injected") }

func TestInjectedD(t *testing.T) { t.Fatal("injected") }

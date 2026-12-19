package linters

import "testing"

func TestConfigureRejectsUnknownOptions(t *testing.T) {
	for _, name := range []string{
		"exhaustive", "exhaustruct", "exhaustruct_v5", "gochecksumtype", "iface", "interfacebloat", "ireturn",
		"inamedparam", "nonamedreturns", "recvcheck", "reassign", "tagalign", "tagliatelle", "varnamelen",
		"grouper", "gosmopolitan", "iotamixing", "asasalint", "godoclint", "unqueryvet", "funcorder",
	} {
		l := Get(name)
		if l == nil || l.Configure == nil {
			t.Errorf("%s: no Configure", name)
			continue
		}
		err := l.Configure(map[string]map[string]any{l.Checks[0].Name: {"no-such-option": true}})
		if err == nil {
			t.Errorf("%s: unknown option accepted", name)
		}
		if err := l.Configure(map[string]map[string]any{"no-such-check": {}}); err == nil {
			t.Errorf("%s: unknown check accepted", name)
		}
	}
}

func TestTagliatelleCaseOption(t *testing.T) {
	l := Get("tagliatelle")
	err := l.Configure(map[string]map[string]any{"tag-case": {"case": map[string]any{
		"rules":     map[string]any{"json": "snake"},
		"overrides": []any{map[string]any{"pkg": "x/y", "ignore": true}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
}

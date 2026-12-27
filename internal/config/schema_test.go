package config

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The keys are read from the types that golyze decodes .golyze.yaml into, so
// that a new one fails this test until Schema has it.
func TestSchemaHasEveryKey(t *testing.T) {
	schema := Schema(nil, []SchemaRule{{ID: "a/b", Fixable: true}})
	definitions := schema["definitions"].(object)
	mapping := func(s any) object { return s.(object)["anyOf"].([]any)[1].(object)["properties"].(object) }

	tags := func(at string, typ reflect.Type) []string {
		var keys []string
		for field := range typ.Fields() {
			key, _, _ := strings.Cut(field.Tag.Get("yaml"), ",")
			if key == "" {
				t.Fatalf("%s: field %s has no yaml tag", at, field.Name)
			}
			keys = append(keys, key)
		}
		return keys
	}
	check := func(at string, keys []string, properties object) {
		t.Helper()
		got, want := slices.Sorted(maps.Keys(properties)), slices.Sorted(slices.Values(keys))
		if !slices.Equal(got, want) {
			t.Errorf("%s: the schema has the keys %v, golyze reads %v", at, got, want)
		}
	}
	field := func(typ reflect.Type, name string) reflect.Type {
		f, ok := typ.FieldByName(name)
		if !ok {
			t.Fatalf("%s has no field %s", typ, name)
		}
		return f.Type.Elem()
	}

	top := schema["properties"].(object)
	file := reflect.TypeFor[file]()
	check("file", tags("file", file), top)
	check("overrides", tags("overrides", field(file, "Overrides")), top["overrides"].(object)["items"].(object)["properties"].(object))
	check("builds", tags("builds", field(file, "Builds")), top["builds"].(object)["additionalProperties"].(object)["properties"].(object))

	rule := tags("a rule", reflect.TypeFor[ruleValue]())
	// premise and style are for the repository's rules, under `rules` only.
	shared := slices.DeleteFunc(slices.Clone(rule), func(k string) bool { return k == "premise" || k == "style" })
	check("a repository rule", rule, mapping(definitions["localRuleUnderRules"]))
	check("a repository rule in an override", shared, mapping(definitions["localRule"]))
	check("a built-in rule with fixes", shared, mapping(definitions["rules"].(object)["properties"].(object)["a/b"]))
}

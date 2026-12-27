package config

import (
	"maps"

	"github.com/golyze/golyze/internal/premise"
)

// SchemaRule describes a built-in rule to Schema.
type SchemaRule struct {
	ID, Doc string
	// Fixable: the rule's value can have `fix`.
	Fixable bool
	// Options are the schemas of the rule's options, by name.
	Options map[string]any
}

type object = map[string]any

func ref(name string) object { return object{"$ref": "#/definitions/" + name} }

// Schema is the JSON Schema of .golyze.yaml, given the presets `extends` can
// name and the built-in rules. The repository's own rules are accepted
// whatever their names, so the schema is the same in every repository.
func Schema(presets []string, rules []SchemaRule) map[string]any {
	builtin := object{}
	for _, r := range rules {
		builtin[r.ID] = builtinRule(r)
	}
	// Without [ab]. No pattern tells whether braces are balanced.
	glob := object{"type": "string", "pattern": `^[^\[\]]*$`}
	levels := []any{}
	for l := Off; l <= Error; l++ {
		levels = append(levels, l.String())
	}
	localOptions := object{"type": []any{"object", "null"}}
	local := func(more object) object {
		properties := object{"level": ref("level"), "options": localOptions, "fix": ref("fix")}
		maps.Copy(properties, more)
		return ruleSchema("A rule of the repository.", properties)
	}
	// The rules of `rules` or of an override: local/ is one of the two
	// definitions, the rest is what both share.
	ruleMap := func(local string) object {
		return object{
			"type":              []any{"object", "null"},
			"allOf":             []any{ref("rules")},
			"patternProperties": object{"^local/": ref(local)},
		}
	}
	return object{
		"$schema": "http://json-schema.org/draft-07/schema#",
		"title":   ".golyze.yaml",
		"type":    []any{"object", "null"},
		"properties": object{
			"extends": object{
				"type":        []any{"array", "null"},
				"description": "Presets and other .golyze.yaml files that this one builds on.",
				"items": object{"anyOf": []any{
					object{"enum": presets},
					object{"type": "string", "pattern": `^(\./|\.\./|/)`},
				}},
			},
			"rules": ruleMap("localRuleUnderRules"),
			"overrides": object{
				"type":        []any{"array", "null"},
				"description": "Rules for the files that globs match.",
				"items": object{
					// A null item is dropped.
					"type": []any{"object", "null"},
					"properties": object{
						"files": object{"type": "array", "minItems": 1, "items": glob},
						"rules": ruleMap("localRule"),
					},
					"required":             []any{"files"},
					"additionalProperties": false,
				},
			},
			"ignores": object{"type": []any{"array", "null"}, "items": glob},
			"builds": object{
				"type":          []any{"object", "null"},
				"description":   "The build to lint.",
				"maxProperties": 1,
				"additionalProperties": object{
					"type": []any{"object", "null"},
					"properties": object{"tags": object{
						"type": []any{"array", "null"},
						// One build tag each, as parse requires.
						"items": object{"type": "string", "pattern": `^[^\s,']*$`},
					}},
					"additionalProperties": false,
				},
			},
		},
		"additionalProperties": false,
		"definitions": object{
			"level": object{"enum": levels},
			"fix":   object{"enum": []any{FixSafe, FixSuggestion}, "description": "Whether the rule's fixes are safe."},
			"rules": object{
				"type":                 []any{"object", "null"},
				"properties":           builtin,
				"patternProperties":    object{"^local/": object{}},
				"additionalProperties": false,
			},
			"localRule": local(nil),
			"localRuleUnderRules": local(object{
				"premise": object{
					"type":                 "object",
					"description":          "What the rule depends on.",
					"properties":           premise.Schema(),
					"minProperties":        1,
					"additionalProperties": false,
				},
				"style": object{"type": "boolean", "description": "Whether the Go rule is about style, so that golyze rule demote can lower it."},
			}),
		},
	}
}

// ruleSchema is a rule's value: its level, or a mapping of these properties.
func ruleSchema(description string, properties object) object {
	return object{
		"description": description,
		"anyOf": []any{
			ref("level"),
			object{
				"type":                 "object",
				"properties":           properties,
				"required":             []any{"level"},
				"additionalProperties": false,
			},
		},
	}
}

func builtinRule(r SchemaRule) object {
	options := object{"type": []any{"object", "null"}, "additionalProperties": false}
	if len(r.Options) > 0 {
		options["properties"] = r.Options
	}
	properties := object{"level": ref("level"), "options": options}
	if r.Fixable {
		properties["fix"] = ref("fix")
	}
	return ruleSchema(r.Doc, properties)
}

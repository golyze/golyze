//go:build ruleguard

package rules

import "github.com/quasilyte/go-ruleguard/dsl"

func sprintString(m dsl.Matcher) {
	m.Match(`fmt.Sprint($s)`).Where(m["s"].Type.Is("string")).Report(`$s is already a string`)
}

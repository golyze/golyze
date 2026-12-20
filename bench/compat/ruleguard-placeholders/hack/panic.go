//go:build ruleguard

package hack

import "github.com/quasilyte/go-ruleguard/dsl"

func noPanic(m dsl.Matcher) {
	m.Match(`panic($_)`).Report(`return an error instead of panicking`)
}

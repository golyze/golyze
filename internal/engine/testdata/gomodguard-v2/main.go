// Package guarded imports a module for each way gomodguard_v2 judges one.
package guarded

import (
	_ "example.com/advised"
	_ "example.com/allowed"
	_ "example.com/banned/one"
	_ "example.com/forked"
	_ "example.com/fresh"
	_ "example.com/homedir"
	_ "example.com/legacy-one"
	_ "example.com/new"
	_ "example.com/old"
	_ "example.com/org/one"
	_ "example.com/re-one"
	_ "example.com/stale"
	_ "example.com/unlisted"
)

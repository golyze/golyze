// Package older is for settings with a deprecated name.
package older

type color int

const (
	red color = iota
	green
	skipBlue
)

// enforced misses green.
func enforced(c color) {
	//exhaustive:enforce
	switch c {
	case red:
	}
}

// unmarked is not checked, because explicit-exhaustive-switch is set.
func unmarked(c color) {
	switch c {
	case green:
	}
}

// texts repeats two strings, one of which ignore-strings names.
func texts() []string {
	return []string{
		"repeated", "repeated", "repeated",
		"ignored", "ignored", "ignored",
	}
}

var _ = []any{enforced, unmarked, texts, skipBlue}

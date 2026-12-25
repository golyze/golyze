package ginkgolinter

// ginkgo-linter:ignore-len-assert-warning
import "strings"

func G(s string) string {
	return strings.TrimSpace(s)
}

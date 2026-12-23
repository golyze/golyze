package ginkgolinter

// ginkgo-linter:ignore-len-assert-warning
import "github.com/onsi/gomega"

func G(x []int) {
	gomega.Expect(len(x)).Should(gomega.Equal(3))
}

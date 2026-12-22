package ginkgolinter

import "github.com/onsi/gomega"

func F(x []int) {
	// ginkgo-linter:ignore-len-assert-warning
	gomega.Expect(len(x)).Should(gomega.Equal(3))
	gomega.Expect(len(x)).Should(gomega.Equal(3))
}

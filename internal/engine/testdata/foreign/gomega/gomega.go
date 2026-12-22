// Package gomega declares what ginkgolinter looks for in a call.
package gomega

import "github.com/onsi/gomega/types"

func Expect(actual any, extra ...any) types.Assertion { return nil }

func Equal(expected any) types.GomegaMatcher { return nil }

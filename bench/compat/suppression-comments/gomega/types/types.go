package types

type GomegaMatcher interface {
	Match(actual any) (bool, error)
}

type Assertion interface {
	Should(m GomegaMatcher, description ...any) bool
	To(m GomegaMatcher, description ...any) bool
}

type AsyncAssertion interface {
	Should(m GomegaMatcher, description ...any) bool
}

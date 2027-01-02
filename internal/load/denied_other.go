//go:build !unix

package load

func denied(string) bool { return false }

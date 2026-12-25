// Package ignored has a file for another platform, which the build leaves
// out but govet's directive analyzer still reads.
package ignored

// Name names the package.
func Name() string { return "ignored" }

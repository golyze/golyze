//go:build !golyze_honor_foreign

package cli

// honorForeign is true only in the golyze that the benchmark compares with
// golangci-lint, which honors //nolint and the like. A build tag decides it, not
// a flag or a variable, so that nothing in a repository or its environment can
// turn the comments on again in a golyze that is installed. Such a build says so.
const honorForeign = false

// buildTags are the tags that a build of this golyze with Go rules needs.
var buildTags []string

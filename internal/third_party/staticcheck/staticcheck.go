// Package staticcheck installs copies of some staticcheck checks' Run
// functions in place of the upstream ones (see README.md).
package staticcheck

import (
	_ "github.com/wadackel/golt/internal/third_party/staticcheck/qf1008"
	_ "github.com/wadackel/golt/internal/third_party/staticcheck/qf1010"
	_ "github.com/wadackel/golt/internal/third_party/staticcheck/qf1012"
	_ "github.com/wadackel/golt/internal/third_party/staticcheck/s1008"
	_ "github.com/wadackel/golt/internal/third_party/staticcheck/s1038"
	_ "github.com/wadackel/golt/internal/third_party/staticcheck/sa1012"
)

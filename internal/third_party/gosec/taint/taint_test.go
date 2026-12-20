package taint

import (
	"fmt"
	"io"
	"log"
	"testing"

	"github.com/securego/gosec/v2"
	"github.com/securego/gosec/v2/analyzers"
	"github.com/securego/gosec/v2/testutils"
)

// TestSamples runs gosec's own samples of every taint analyzer against the
// copy, which gosec loads in place of its analyzer as golyze does.
func TestSamples(t *testing.T) {
	samples := map[string][]testutils.CodeSample{
		"G120": testutils.SampleCodeG120,
		"G701": testutils.SampleCodeG701,
		"G702": testutils.SampleCodeG702,
		"G703": testutils.SampleCodeG703,
		"G704": testutils.SampleCodeG704,
		"G705": testutils.SampleCodeG705,
		"G706": testutils.SampleCodeG706,
		"G707": testutils.SampleCodeG707,
		"G708": testutils.SampleCodeG708,
		"G709": testutils.SampleCodeG709,
		"G710": testutils.SampleCodeG710,
	}
	upstream, _ := analyzers.Generate(false).AnalyzersInfo()
	logger := log.New(io.Discard, "", 0)
	for id, create := range Analyzers() {
		def, ok := upstream[id]
		if !ok {
			t.Errorf("gosec has no analyzer %s", id)
			continue
		}
		t.Run(id, func(t *testing.T) {
			if len(samples[id]) == 0 {
				t.Fatalf("no samples for %s", id)
			}
			def.Create = create
			for n, sample := range samples[id] {
				a := gosec.NewAnalyzer(sample.Config, false, false, false, 1, logger)
				a.LoadAnalyzers(map[string]analyzers.AnalyzerDefinition{id: def}, nil)
				pkg := testutils.NewTestPackage()
				defer pkg.Close()
				for i, code := range sample.Code {
					pkg.AddFile(fmt.Sprintf("sample_%d_%d.go", n, i), code)
				}
				if err := pkg.Build(); err != nil {
					t.Fatal(err)
				}
				if err := a.Process(nil, pkg.Path); err != nil {
					t.Fatal(err)
				}
				if issues, _, _ := a.Report(); len(issues) != sample.Errors {
					t.Errorf("sample %d: %d issues, want %d", n, len(issues), sample.Errors)
				}
			}
		})
	}
}

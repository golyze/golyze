package cli

import (
	"maps"
	"strings"
	"testing"
)

const (
	explainBelow = "golyze: configurations below have their own rule with this ID:\n"
	testBelow    = "golyze: rules of configurations below are not tested here:\n"
)

func TestRulesOfConfigurationsBelow(t *testing.T) {
	const on = "rules: {local/r: error}\n"
	goModule := map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n"}
	inSvc := map[string]string{"svc/golyze.yaml": on, "svc/.golyze/rules/r.yaml": noTimeNow}
	const unknown = "golyze: unknown rule \"local/r\"\n"
	const inSvcOnly = "  (cd 'svc' && golyze explain local/r)\n"
	const ok = "ok   local/r (1 invalid, 1 valid)\n"
	for _, tc := range []struct {
		name  string
		files []map[string]string
		args  string
		code  int
		// stdout is how the output starts.
		stdout, stderr string
	}{
		{
			name: "explain", files: []map[string]string{inSvc}, args: "explain local/r",
			code: 2, stderr: unknown + explainBelow + inSvcOnly,
		},
		{
			name: "explain a rule that no configuration has", files: []map[string]string{inSvc}, args: "explain local/s",
			code: 2, stderr: "golyze: unknown rule \"local/s\"\n",
		},
		{
			name: "explain another rule with the ID", files: []map[string]string{inSvc, {"golyze.yaml": on, ".golyze/rules/r.yaml": noTimeNow}}, args: "explain local/r",
			stdout: "local/r: Do not call time.Now.\n", stderr: explainBelow + inSvcOnly,
		},
		{
			name: "explain the same rule", files: []map[string]string{{"golyze.yaml": on, ".golyze/rules/r.yaml": noTimeNow, "svc/golyze.yaml": "extends: [../golyze.yaml]\n"}}, args: "explain local/r",
			stdout: "local/r: Do not call time.Now.\n",
		},
		{
			name: "explain with --config", files: []map[string]string{inSvc, {"golyze.yaml": "rules: {}\n"}}, args: "explain --config golyze.yaml local/r",
			code: 2, stderr: unknown,
		},
		{
			// It is not built to find it.
			name: "explain a Go rule", files: []map[string]string{{"svc/golyze.yaml": on, "svc/.golyze/rules/go.mod": "module example.com/rules\n"}}, args: "explain local/r",
			code: 2, stderr: unknown + explainBelow + inSvcOnly,
		},
		{
			name: "explain a rule that several take from one", files: []map[string]string{inSvc, {"a/golyze.yaml": "extends: [../svc/golyze.yaml]\n"}}, args: "explain local/r",
			code: 2, stderr: unknown + explainBelow + inSvcOnly,
		},
		{
			name: "explain different rules", files: []map[string]string{inSvc, {"a/golyze.yaml": on, "a/.golyze/rules/r.yaml": noTimeNow}}, args: "explain local/r",
			code: 2, stderr: unknown + explainBelow + "  (cd 'a' && golyze explain local/r)\n" + inSvcOnly,
		},
		{
			name: "explain a rule of another module", files: []map[string]string{inSvc, {"svc/go.mod": "module example.com/svc\n"}}, args: "explain local/r",
			code: 2, stderr: unknown + explainBelow + inSvcOnly,
		},
		{
			name: "explain what go leaves out", files: []map[string]string{{
				"testdata/golyze.yaml": on, "testdata/.golyze/rules/r.yaml": noTimeNow,
				"left/golyze.yaml": on, "left/.golyze/rules/r.yaml": noTimeNow, "go.mod": "module example.com/m\n\ngo 1.27\n\nignore ./left\n",
			}}, args: "explain local/r",
			code: 2, stderr: unknown,
		},
		{
			name: "rule test without rules here", files: []map[string]string{inSvc}, args: "rule test",
			code: 2, stderr: "golyze: no rules to test\n" + testBelow + "  (cd 'svc' && golyze rule test)\n",
		},
		{
			name: "rule test", files: []map[string]string{inSvc, {"golyze.yaml": on, ".golyze/rules/r.yaml": noTimeNow, "same/golyze.yaml": "extends: [../golyze.yaml]\n"}}, args: "rule test",
			stdout: ok, stderr: testBelow + "  (cd 'svc' && golyze rule test)\n",
		},
		{
			name: "rule test with a broken configuration below", files: []map[string]string{{"golyze.yaml": on, ".golyze/rules/r.yaml": noTimeNow, "svc/golyze.yaml": "nonsense: 1\n"}}, args: "rule test",
			stdout: ok, stderr: testBelow + "  (cd 'svc' && golyze rule test)\n",
		},
		{
			name: "rule test of a file", files: []map[string]string{inSvc}, args: "rule test svc/.golyze/rules/r.yaml",
			stdout: ok,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := maps.Clone(goModule)
			for _, f := range tc.files {
				maps.Copy(files, f)
			}
			module(t, files)
			code, stdout, stderr := run(strings.Fields(tc.args)...)
			if code != tc.code || !strings.HasPrefix(stdout, tc.stdout) || tc.stdout == "" && stdout != "" || stderr != tc.stderr {
				t.Errorf("exit %d, want %d\n%s%swant\n%s%s", code, tc.code, stdout, stderr, tc.stdout, tc.stderr)
			}
		})
	}
}

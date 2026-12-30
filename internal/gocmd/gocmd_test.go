package gocmd

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
)

func TestOutput(t *testing.T) {
	in := In{Dir: t.TempDir(), Env: append(exec.Command("go").Environ(), "GOWORK=off", "GOFLAGS=")}
	out, err := in.Output(t.Context(), "env", "GOWORK")
	if err != nil || strings.TrimSpace(string(out)) != "off" {
		t.Errorf("go env GOWORK = %q, %v", out, err)
	}

	_, err = in.Output(t.Context(), "list", ".")
	failed, ok := errors.AsType[*Error](err)
	if !ok || failed.Command != "go list" || !strings.Contains(failed.Stderr, "go.mod") || !strings.Contains(err.Error(), failed.Stderr) {
		t.Errorf("the error of go list without a module is %v, which does not say why", err)
	}
	if _, ok := errors.AsType[*exec.ExitError](err); !ok {
		t.Errorf("%v has no exit status", err)
	}

	why := errors.New("no longer needed")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(why)
	if _, err := in.Output(ctx, "version"); !errors.Is(err, why) {
		t.Errorf("the error of a cancelled command is %v", err)
	}
}

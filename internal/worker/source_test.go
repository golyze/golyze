package worker

import (
	"strings"
	"testing"
)

func TestDownloadError(t *testing.T) {
	const old = "github.com/golyze/golyze@v0.0.8 requires go >= 1.27 (running go 1.26.0; GOTOOLCHAIN=local)"
	got := downloadError(old).Error()
	for _, want := range []string{"needs Go 1.27 or later", "is of Go 1.26.0, and GOTOOLCHAIN=local keeps", "Set GOTOOLCHAIN=auto", buildEnv + "=prebuilt"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "GOPROXY") {
		t.Errorf("the network is not to blame:\n%s", got)
	}
	if got := downloadError("no route to host").Error(); !strings.Contains(got, "GOPROXY") {
		t.Errorf("no word on GOPROXY:\n%s", got)
	}
}

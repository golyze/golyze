package texts

import (
	"archive/tar"
	"net/http"
	"os/exec"
	"strings"

	"example.com/texts/api"
	"example.com/texts/old"
)

var _ old.T

func OtherShadowed(n int) {
	user := n
	err := error(nil)
	if n > 1 {
		user := n + 1
		err := error(nil)
		_, _ = user, err
	}
	_, _ = user, err
}

func OtherDeprecated(t *api.T, h tar.Header) string {
	_ = t.F
	t.M()
	api.Other()
	_ = h.Xattrs
	return strings.Title("x")
}

func OtherContexts() {
	_, _ = http.Get("http://localhost")
	_, _ = http.DefaultClient.Get("http://localhost")
	_ = exec.Command("true")
}

func OtherConverts(n int, u uint64) {
	_ = uint8(n)
	_ = int32(n)
	_ = int(u)
	_ = int8(u)
	_ = uint32(u)
}

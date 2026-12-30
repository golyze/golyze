package tempdir

import "os"

func bad(parent string) {
	_, _ = os.MkdirTemp("", "golyze-")     // want `stays when Ctrl-C ends golyze`
	_, _ = os.MkdirTemp(parent, "golyze-") // want `stays when Ctrl-C ends golyze`
	_, _ = os.CreateTemp(parent, "*.json") // want `stays when Ctrl-C ends golyze`
}

func good(dir string) {
	_ = os.Mkdir(dir, 0o755)
}

package cli

import (
	"bytes"
	"io"
	"os"
	"runtime/pprof"
)

// startCPUProfile starts a profile that goes to file, if it has a name, and to
// what stop returns. A process can have one profile at a time.
func startCPUProfile(file string) (stop func() []byte, err error) {
	var b bytes.Buffer
	to := io.Writer(&b)
	end := func() {}
	if file != "" {
		f, err := os.Create(file)
		if err != nil {
			return nil, err
		}
		to, end = io.MultiWriter(f, &b), func() { _ = f.Close() }
	}
	if err := pprof.StartCPUProfile(to); err != nil {
		end()
		return nil, err
	}
	return func() []byte {
		pprof.StopCPUProfile()
		end()
		return b.Bytes()
	}, nil
}

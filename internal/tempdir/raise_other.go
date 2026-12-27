//go:build !unix

package tempdir

import "os"

// Raise ends this process, which cannot send itself a signal here.
func Raise(os.Signal) { os.Exit(1) }

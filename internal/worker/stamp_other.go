//go:build !linux && !darwin

package worker

import "errors"

func stampOf(string) (stamp, error) {
	return stamp{}, errors.New("golyze does not know here whether a file changed during the build")
}

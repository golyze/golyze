package gosec

import "os"

func F(p string) error {
	f, err := os.Open(p) // #nosec G304 -- the caller checks it
	if err != nil {
		return err
	}
	f, err = os.Open(p) //gosec:disable G304 -- the caller checks it
	if err != nil {
		return err
	}
	/* #nosec G304 */ f, err = os.Open(p)
	if err != nil {
		return err
	}
	f, err = os.Open(p) // #nosec G101 -- another rule
	if err != nil {
		return err
	}
	return f.Close()
}

// #nosec
func G(p string) (*os.File, error) {
	return os.Open(p)
}

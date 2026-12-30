package maporder

import (
	"fmt"
	"os"
)

func bad(m map[string]int) (string, error) {
	for name, n := range m {
		if n > 1 {
			return name, nil // want `order of a map differs`
		}
		if n < 0 {
			return "", fmt.Errorf("%s is negative", name) // want `order of a map differs`
		}
	}
	return "", nil
}

func good(m map[string]int, names []string) (string, error) {
	for name, n := range m {
		if n == 1 {
			return name, nil
		}
		if _, err := os.Stat(name); err != nil {
			return "", err
		}
		if n > 1 {
			return "several", nil
		}
		_ = func() string { return name }
	}
	for _, name := range names {
		return name, nil
	}
	return "", nil
}

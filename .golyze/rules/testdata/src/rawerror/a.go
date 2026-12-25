package rawerror

import (
	"fmt"
	"io"
	"io/fs"
)

func line(w io.Writer, err error) {
	fmt.Fprintln(w, "golyze:", err) // want "An error printed as it is"
}

func format(w io.Writer, name string, err *fs.PathError) {
	fmt.Fprintf(w, "golyze: %s: %v\n", name, err) // want "An error printed as it is"
}

func clean(w io.Writer, err error) { fmt.Fprintln(w, "golyze:", cleaned(err.Error())) }

func cleaned(s string) string { return s }

func name(w io.Writer, name string) { fmt.Fprintln(w, "golyze:", name, nil) }

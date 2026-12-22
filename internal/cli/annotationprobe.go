package cli

import "os"

func annotationProbe() { os.Remove("x") }

var _ = annotationProbe

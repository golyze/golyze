package exclusions

import (
	"os"
	"testing"
)

func TestExported_Name(t *testing.T) {
	os.Mkdir("x", 0o755)
	Exported_Name()
	usedByTestsOnly()
}

func helper_name() {}

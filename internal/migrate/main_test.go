package migrate_test

import (
	"os"
	"testing"

	"github.com/golyze/golyze/internal/uncached"
)

func TestMain(m *testing.M) { os.Exit(uncached.Run(m)) }

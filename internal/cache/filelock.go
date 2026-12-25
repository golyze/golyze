package cache

import (
	"os"
	"time"
)

// Lock takes the lock on a file for this process alone, and creates the file. It
// lasts until the returned file is closed, and is an error when another process
// still has it after wait.
func Lock(name string, wait time.Duration) (*os.File, error) { return lock(name, true, wait) }

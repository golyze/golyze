package main

import (
	"os"

	"github.com/golyze/golyze/internal/worker"
)

func main() {
	if err := worker.WritePack(os.Args[1], os.Args[2]); err != nil {
		panic(err)
	}
}

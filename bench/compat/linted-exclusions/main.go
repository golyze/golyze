package main

import (
	"os"
	"os/exec"

	"example.com/linted/db"
)

func onlyTests() {}

func nobody() {}

func main() {
	c := &db.Conn{}
	defer c.Close()
	c.Sync()
	os.Stdout.Write(nil)
	os.Stderr.Truncate(0)
	db.OldName()
	db.Older()
	cmd := os.Args[1]
	_ = exec.Command(cmd).Run()
	other(c)
}

package main

import "example.com/linted/db"

func other(c *db.Conn) {
	defer c.Close()
	c.Sync()
	db.OldName()
}

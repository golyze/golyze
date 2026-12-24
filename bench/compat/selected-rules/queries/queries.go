// Package queries reads a database.
package queries

import (
	"context"
	"database/sql"
	"fmt"
)

// all selects every column.
const all = "SELECT * FROM users"

// joined is a query in two parts.
func joined(table string) string {
	return "SELECT * " + "FROM " + table
}

// names runs a query in a loop.
func names(ctx context.Context, db *sql.DB, ids []int) error {
	for _, id := range ids {
		rows, err := db.QueryContext(ctx, "SELECT name FROM users WHERE id = ?", id)
		if err != nil {
			return err
		}
		_ = rows.Close()
	}
	return nil
}

// find builds a query from its input.
func find(ctx context.Context, db *sql.DB, name string) (*sql.Rows, error) {
	return db.QueryContext(ctx, fmt.Sprintf("SELECT id FROM users WHERE name = '%s'", name))
}

// change leaves its transaction open.
func change(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE users SET name = 'x'")
	return err
}

var _ = []any{all, joined, names, find, change}

package database

import "database/sql"

// SQL exposes the underlying connection pool to black-box tests.
func (d *DB) SQL() *sql.DB {
	return d.db
}

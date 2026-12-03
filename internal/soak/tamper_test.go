package soak

import (
	"database/sql"
	"fmt"

	_ "github.com/mattn/go-sqlite3"
)

// tamper changes the stored payload of one op so that the hash chain no longer matches.
func tamper(path string) error {
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		return err
	}
	defer db.Close()
	// The log refuses updates through its triggers; an attacker with the file would drop them first.
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type='trigger' AND tbl_name='ops'`)
	if err != nil {
		return err
	}
	var names []string
	for rows.Next() {
		var n string
		rows.Scan(&n)
		names = append(names, n)
	}
	rows.Close()
	for _, n := range names {
		if _, err := db.Exec("DROP TRIGGER " + n); err != nil {
			return err
		}
	}
	res, err := db.Exec(`UPDATE ops SET payload = replace(payload, 'soak 2', 'soak X') WHERE payload LIKE '%soak 2%'`)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("tamper: nothing to change")
	}
	return nil
}

package sdk

import (
	"database/sql"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

type SQLite struct{ db *sql.DB }

func Open() *SQLite {
	root := ConfigDirectory()
	os.MkdirAll(root, 0750)
	name := os.Getenv("KIOSK_PLUGIN_NAME")
	if name == "" {
		name = "plugin"
	}
	database, err := sql.Open("sqlite", filepath.Join(root, name+".db"))
	if err != nil {
		return &SQLite{}
	}
	database.Exec(`CREATE TABLE IF NOT EXISTS settings (key TEXT PRIMARY KEY, value TEXT NOT NULL)`)
	return &SQLite{db: database}
}

func (d *SQLite) Get(key string) (string, bool) {
	if d == nil || d.db == nil {
		return "", false
	}
	var value string
	if d.db.QueryRow(`SELECT value FROM settings WHERE key=?`, key).Scan(&value) != nil {
		return "", false
	}
	return value, true
}
func (d *SQLite) Set(key, value string) error {
	if d == nil || d.db == nil {
		return os.ErrInvalid
	}
	_, err := d.db.Exec(`INSERT INTO settings (key,value) VALUES (?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}

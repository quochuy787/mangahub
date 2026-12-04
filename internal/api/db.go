package api

import "database/sql"

// OpenDB opens the backend database (users and libraries) and creates its schema.
func OpenDB(path string) (*sql.DB, error) {
	db, err := sql.Open(driverName, path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`
	CREATE TABLE IF NOT EXISTS users (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		username TEXT NOT NULL UNIQUE,
		password_hash TEXT NOT NULL,
		created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP);
	CREATE TABLE IF NOT EXISTS user_library (
		user_id INTEGER NOT NULL REFERENCES users(id),
		manga_id TEXT NOT NULL,
		status TEXT NOT NULL CHECK (status IN ('plan-to-read','reading','completed')),
		current_chapter INTEGER NOT NULL DEFAULT 0 CHECK (current_chapter >= 0),
		updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
		version INTEGER NOT NULL DEFAULT 1,
		UNIQUE (user_id, manga_id));`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

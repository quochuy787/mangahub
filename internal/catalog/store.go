package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// Manga is one catalog record.
type Manga struct {
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	Author        string   `json:"author"`
	Genres        []string `json:"genres"`
	Status        string   `json:"status"`
	TotalChapters int32    `json:"total_chapters"`
	Description   string   `json:"description"`
}

// Store owns the catalog database.
type Store struct{ db *sql.DB }

const columns = "id, title, author, genres, status, total_chapters, description"

// Open creates the schema and imports the seed file only if the catalog is empty.
func Open(dbPath, seedPath string) (*Store, error) {
	db, err := sql.Open(driverName, dbPath)
	if err != nil {
		return nil, err
	}
	// One connection avoids "database is locked" errors at this scale.
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.init(seedPath); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close releases the database.
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) init(seedPath string) error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS manga (
		id TEXT PRIMARY KEY,
		title TEXT NOT NULL,
		author TEXT NOT NULL,
		genres TEXT NOT NULL,
		status TEXT NOT NULL,
		total_chapters INTEGER NOT NULL CHECK (total_chapters >= 0),
		description TEXT NOT NULL)`)
	if err != nil {
		return err
	}
	var count int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM manga").Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	raw, err := os.ReadFile(seedPath)
	if err != nil {
		return fmt.Errorf("read seed: %w", err)
	}
	var items []Manga
	if err := json.Unmarshal(raw, &items); err != nil {
		return fmt.Errorf("parse seed: %w", err)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, m := range items {
		_, err := tx.Exec("INSERT INTO manga ("+columns+") VALUES (?,?,?,?,?,?,?)",
			m.ID, m.Title, m.Author, strings.Join(m.Genres, ","), m.Status, m.TotalChapters, m.Description)
		if err != nil {
			return fmt.Errorf("insert %s: %w", m.ID, err)
		}
	}
	return tx.Commit()
}

type scanner interface{ Scan(...any) error }

func scan(row scanner) (Manga, error) {
	var m Manga
	var genres string
	err := row.Scan(&m.ID, &m.Title, &m.Author, &genres, &m.Status, &m.TotalChapters, &m.Description)
	m.Genres = strings.Split(genres, ",")
	return m, err
}

// Search matches part of a title, ignoring case. An empty query lists everything.
func (s *Store) Search(ctx context.Context, q string) ([]Manga, error) {
	rows, err := s.db.QueryContext(ctx,
		"SELECT "+columns+" FROM manga WHERE instr(lower(title), lower(?)) > 0 OR ? = '' ORDER BY title",
		q, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Manga
	for rows.Next() {
		m, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// Get returns sql.ErrNoRows when the ID is unknown.
func (s *Store) Get(ctx context.Context, id string) (Manga, error) {
	return scan(s.db.QueryRowContext(ctx, "SELECT "+columns+" FROM manga WHERE id = ?", id))
}

// Raise sets a higher chapter count. ok is false if nothing was changed.
func (s *Store) Raise(ctx context.Context, id string, total int32) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		"UPDATE manga SET total_chapters = ? WHERE id = ? AND total_chapters < ?", total, id, total)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

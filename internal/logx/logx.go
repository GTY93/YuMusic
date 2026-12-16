package logx

import (
	"database/sql"
	"log/slog"
)

// Store writes human readable system logs into SQLite so the admin UI can show
// them. Secrets must never be passed to Write.
type Store struct {
	db *sql.DB
}

// New returns a log store bound to db.
func New(db *sql.DB) *Store { return &Store{db: db} }

// Write inserts a log row and mirrors it to the process logger.
func (s *Store) Write(level, area, message string) {
	if s != nil && s.db != nil {
		_, _ = s.db.Exec(`INSERT INTO logs(at, level, area, message) VALUES(strftime('%s','now')*1000, ?, ?, ?)`, level, area, message)
		// Keep the table bounded.
		_, _ = s.db.Exec(`DELETE FROM logs WHERE id NOT IN (SELECT id FROM logs ORDER BY id DESC LIMIT 1000)`)
	}
	switch level {
	case "error":
		slog.Error(message, "area", area)
	case "warn":
		slog.Warn(message, "area", area)
	default:
		slog.Info(message, "area", area)
	}
}

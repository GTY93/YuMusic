package db

import (
	"path/filepath"
	"testing"
)

func TestOpenAndMigrate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "yumusic.db")
	d, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer d.Close()

	if err := Migrate(d); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if got := SchemaVersion(d); got < 2 {
		t.Fatalf("schema version = %d, want >= 2", got)
	}
	// Migrating again must be a no-op.
	if err := Migrate(d); err != nil {
		t.Fatalf("second migrate: %v", err)
	}
	if got := SchemaVersion(d); got < 2 {
		t.Fatalf("schema version after re-run = %d", got)
	}
	for _, table := range []string{"users", "sessions", "sources", "tracks", "albums", "artists", "playlists", "likes", "history", "progress", "user_prefs", "logs", "settings"} {
		var name string
		if err := d.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&name); err != nil {
			t.Errorf("table %s missing: %v", table, err)
		}
	}
	// WAL and foreign keys must be active.
	var mode string
	if err := d.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil || mode != "wal" {
		t.Errorf("journal_mode = %q, want wal (err=%v)", mode, err)
	}
	var fk int
	if err := d.QueryRow(`PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
		t.Errorf("foreign_keys = %d, want 1 (err=%v)", fk, err)
	}
}

func TestMigratePreservesData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "yumusic.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := Migrate(d); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO settings(key, value) VALUES('site_name','测试站点')`); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(d); err != nil {
		t.Fatal(err)
	}
	var v string
	if err := d.QueryRow(`SELECT value FROM settings WHERE key='site_name'`).Scan(&v); err != nil || v != "测试站点" {
		t.Fatalf("data lost after migration: %q err=%v", v, err)
	}
}

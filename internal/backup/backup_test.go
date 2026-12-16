package backup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"yumusic/internal/db"
)

func newManager(t *testing.T) (*Manager, string) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "yumusic.db")
	d, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := db.Migrate(d); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO settings(key, value) VALUES('site_name','备份测试')`); err != nil {
		t.Fatal(err)
	}
	backupDir := filepath.Join(dir, "backups")
	return New(d, dbPath, backupDir), dir
}

func TestCreateListValidateDelete(t *testing.T) {
	m, _ := newManager(t)
	f, err := m.Create("manual")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !strings.HasSuffix(f.Name, ".db") || f.Size <= 0 || f.SHA256 == "" {
		t.Fatalf("unexpected backup file: %+v", f)
	}
	list, err := m.List()
	if err != nil || len(list) != 1 || list[0].Name != f.Name {
		t.Fatalf("list = %+v, err=%v", list, err)
	}
	if _, err := m.Validate(f.Name); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if _, err := m.Path("../yumusic.db"); err == nil {
		t.Fatal("path traversal must be rejected")
	}
	if _, err := m.Validate("../../etc/passwd"); err == nil {
		t.Fatal("invalid backup name must be rejected")
	}
	if err := m.Delete(f.Name); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if list, _ := m.List(); len(list) != 0 {
		t.Fatalf("backup not deleted: %+v", list)
	}
}

func TestValidateDetectsCorruption(t *testing.T) {
	m, _ := newManager(t)
	f, err := m.Create("manual")
	if err != nil {
		t.Fatal(err)
	}
	p, _ := m.Path(f.Name)
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	b[len(b)-1] ^= 0xff
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Validate(f.Name); err == nil {
		t.Fatal("corrupted backup must fail validation")
	}
}

func TestRestoreReplacesData(t *testing.T) {
	m, dir := newManager(t)
	f, err := m.Create("manual")
	if err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(filepath.Join(dir, "yumusic.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.Exec(`UPDATE settings SET value='被修改' WHERE key='site_name'`); err != nil {
		t.Fatal(err)
	}
	restored, err := m.Restore(f.Name)
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if restored.Name != f.Name {
		t.Fatalf("restored = %+v", restored)
	}
	var v string
	if err := d.QueryRow(`SELECT value FROM settings WHERE key='site_name'`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	if v != "备份测试" {
		t.Fatalf("settings after restore = %q", v)
	}
	// Restore must create a pre-restore safety snapshot.
	list, _ := m.List()
	found := false
	for _, b := range list {
		if b.Label == "pre-restore" {
			found = true
		}
	}
	if !found {
		t.Fatal("pre-restore snapshot was not created")
	}
}

func TestPrune(t *testing.T) {
	m, _ := newManager(t)
	for i := 0; i < 3; i++ {
		if _, err := m.Create("manual"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(1100 * time.Millisecond) // backup names have second resolution
	}
	m.Prune(2)
	list, err := m.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("prune kept %d backups, want 2", len(list))
	}
}

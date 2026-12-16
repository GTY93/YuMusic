// Package backup creates consistent SQLite snapshots and restores them.
package backup

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// File describes a backup snapshot on disk.
type File struct {
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	CreatedAt int64  `json:"createdAt"`
	SHA256    string `json:"sha256"`
	Label     string `json:"label"`
}

// Manager handles backup files in the backup directory.
type Manager struct {
	db        *sql.DB
	dbPath    string
	backupDir string
}

// New returns a backup manager.
func New(db *sql.DB, dbPath, backupDir string) *Manager {
	return &Manager{db: db, dbPath: dbPath, backupDir: backupDir}
}

var nameRe = regexp.MustCompile(`^[A-Za-z0-9._-]+\.db$`)

// Create writes a consistent snapshot using VACUUM INTO.
func (m *Manager) Create(label string) (File, error) {
	if err := os.MkdirAll(m.backupDir, 0o750); err != nil {
		return File{}, err
	}
	now := time.Now()
	name := fmt.Sprintf("yumusic-%s.db", now.Format("20060102-150405"))
	if label == "pre-restore" {
		name = fmt.Sprintf("pre-restore-%s.db", now.Format("20060102-150405"))
	}
	path := filepath.Join(m.backupDir, name)
	_ = os.Remove(path)
	if _, err := m.db.Exec(`VACUUM INTO '` + strings.ReplaceAll(path, "'", "''") + `'`); err != nil {
		return File{}, fmt.Errorf("备份失败：%w", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return File{}, err
	}
	sum, err := fileSHA256(path)
	if err != nil {
		return File{}, err
	}
	f := File{Name: name, Size: info.Size(), CreatedAt: now.UnixMilli(), SHA256: sum, Label: label}
	meta, _ := json.Marshal(f)
	_ = os.WriteFile(strings.TrimSuffix(path, ".db")+".json", meta, 0o640)
	// Keep a copy of the credential encryption key next to the snapshot so a
	// restore onto a fresh host can still decrypt WebDAV passwords.
	if key, err := os.ReadFile(filepath.Join(filepath.Dir(m.dbPath), "secret.key")); err == nil && len(key) > 0 {
		_ = os.WriteFile(strings.TrimSuffix(path, ".db")+".key", key, 0o600)
	}
	return f, nil
}

// Path returns the absolute path of a backup snapshot after validating its
// name.
func (m *Manager) Path(name string) (string, error) {
	if !nameRe.MatchString(name) {
		return "", errors.New("备份文件名无效")
	}
	p := filepath.Join(m.backupDir, name)
	if _, err := os.Stat(p); err != nil {
		return "", errors.New("备份文件不存在")
	}
	return p, nil
}

// List returns backups newest first.
func (m *Manager) List() ([]File, error) {
	entries, err := os.ReadDir(m.backupDir)
	if err != nil {
		if os.IsNotExist(err) {
			return []File{}, nil
		}
		return nil, err
	}
	out := []File{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".db") || !nameRe.MatchString(e.Name()) {
			continue
		}
		path := filepath.Join(m.backupDir, e.Name())
		info, err := e.Info()
		if err != nil {
			continue
		}
		f := File{Name: e.Name(), Size: info.Size(), CreatedAt: info.ModTime().UnixMilli()}
		if b, err := os.ReadFile(strings.TrimSuffix(path, ".db") + ".json"); err == nil {
			_ = json.Unmarshal(b, &f)
		}
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out, nil
}

// Validate checks that a backup file is a readable SQLite database that passes
// integrity_check.
func (m *Manager) Validate(name string) (File, error) {
	if !nameRe.MatchString(name) {
		return File{}, errors.New("备份文件名无效")
	}
	path := filepath.Join(m.backupDir, name)
	info, err := os.Stat(path)
	if err != nil {
		return File{}, errors.New("备份文件不存在")
	}
	f := File{Name: name, Size: info.Size(), CreatedAt: info.ModTime().UnixMilli()}
	if b, err := os.ReadFile(strings.TrimSuffix(path, ".db") + ".json"); err == nil {
		_ = json.Unmarshal(b, &f)
	}
	sum, err := fileSHA256(path)
	if err != nil {
		return f, err
	}
	if f.SHA256 != "" && f.SHA256 != sum {
		return f, errors.New("备份文件校验和不匹配，文件可能已损坏")
	}
	head := make([]byte, 16)
	file, err := os.Open(path)
	if err != nil {
		return f, err
	}
	_, _ = io.ReadFull(file, head)
	file.Close()
	if string(head) != "SQLite format 3\x00" {
		return f, errors.New("不是有效的 SQLite 数据库文件")
	}
	check, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return f, err
	}
	defer check.Close()
	var result string
	if err := check.QueryRow(`PRAGMA integrity_check`).Scan(&result); err != nil {
		return f, fmt.Errorf("完整性检查失败：%w", err)
	}
	if !strings.EqualFold(result, "ok") {
		return f, errors.New("备份完整性检查未通过：" + result)
	}
	var tables int
	_ = check.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table'`).Scan(&tables)
	if tables < 10 {
		return f, errors.New("备份内容不完整，缺少数据表")
	}
	return f, nil
}

var restoreTables = []string{
	"users", "settings", "sources", "scan_jobs", "artists", "albums", "tracks", "track_lyrics",
	"playlists", "playlist_tracks", "likes", "history", "progress", "user_prefs", "logs", "login_attempts", "sessions",
}

// Restore replaces the live database content with the given backup. A safety
// snapshot of the current database is written first.
func (m *Manager) Restore(name string) (File, error) {
	f, err := m.Validate(name)
	if err != nil {
		return f, err
	}
	if _, err := m.Create("pre-restore"); err != nil {
		return f, fmt.Errorf("恢复前自动备份失败：%w", err)
	}
	path := filepath.Join(m.backupDir, name)
	ctx := context.Background()
	conn, err := m.db.Conn(ctx)
	if err != nil {
		return f, err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		return f, err
	}
	defer conn.ExecContext(ctx, `PRAGMA foreign_keys = ON`)
	if _, err := conn.ExecContext(ctx, `ATTACH DATABASE ? AS bak`, path); err != nil {
		return f, fmt.Errorf("无法读取备份文件：%w", err)
	}
	defer conn.ExecContext(ctx, `DETACH DATABASE bak`)
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return f, err
	}
	// Delete children first, then insert parents first.
	for i := len(restoreTables) - 1; i >= 0; i-- {
		if _, err := conn.ExecContext(ctx, `DELETE FROM main.`+restoreTables[i]); err != nil {
			conn.ExecContext(ctx, `ROLLBACK`)
			return f, fmt.Errorf("清理数据表失败：%w", err)
		}
	}
	for _, t := range restoreTables {
		// Skip tables that do not exist in older backups.
		var n int
		if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM bak.sqlite_master WHERE type='table' AND name=?`, t).Scan(&n); err != nil || n == 0 {
			continue
		}
		if _, err := conn.ExecContext(ctx, `INSERT INTO main.`+t+` SELECT * FROM bak.`+t); err != nil {
			conn.ExecContext(ctx, `ROLLBACK`)
			return f, fmt.Errorf("写入数据表 %s 失败：%w", t, err)
		}
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		conn.ExecContext(ctx, `ROLLBACK`)
		return f, fmt.Errorf("提交恢复事务失败：%w", err)
	}
	return f, nil
}

// Delete removes a backup and its metadata file.
func (m *Manager) Delete(name string) error {
	if !nameRe.MatchString(name) {
		return errors.New("备份文件名无效")
	}
	path := filepath.Join(m.backupDir, name)
	if err := os.Remove(path); err != nil {
		return err
	}
	_ = os.Remove(strings.TrimSuffix(path, ".db") + ".key")
	_ = os.Remove(strings.TrimSuffix(path, ".db") + ".json")
	return nil
}

// Prune keeps only the newest keep snapshots.
func (m *Manager) Prune(keep int) {
	if keep <= 0 {
		return
	}
	files, err := m.List()
	if err != nil || len(files) <= keep {
		return
	}
	for _, f := range files[keep:] {
		_ = m.Delete(f.Name)
	}
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

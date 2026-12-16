package library

import (
	"database/sql"
	"errors"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"yumusic/internal/auth"
	"yumusic/internal/config"
	"yumusic/internal/logx"
)

// Source is a music library location: a read-only local directory or a WebDAV
// root. The password is never serialized to clients.
type Source struct {
	ID             int64  `json:"id"`
	Name           string `json:"name"`
	Type           string `json:"type"`
	RootPath       string `json:"rootPath"`
	URL            string `json:"url"`
	Username       string `json:"username"`
	Password       string `json:"password,omitempty"`
	HasPassword    bool   `json:"hasPassword"`
	RemotePath     string `json:"remotePath"`
	ScanInterval   int    `json:"scanInterval"`
	Enabled        bool   `json:"enabled"`
	AllowCache     bool   `json:"allowCache"`
	AllowTranscode bool   `json:"allowTranscode"`
	Status         string `json:"status"`
	StatusMessage  string `json:"statusMessage"`
	Scanning       bool   `json:"scanning"`
	LastScanAt     int64  `json:"lastScanAt"`
	LastScanError  string `json:"lastScanError"`
	CreatedAt      int64  `json:"createdAt"`
	UpdatedAt      int64  `json:"updatedAt"`

	passwordEnc string
}

// Service bundles library management: sources, scanning, covers, lyrics and
// audio streaming.
type Service struct {
	db    *sql.DB
	cfg   *config.Config
	keys  []byte
	scan  *scanState
	trans *transcodeState
	log   *logx.Store

	srcMu         sync.Mutex
	srcCache      map[int64]cachedSource
	davMu         sync.Mutex
	davClients    map[int64]*davClientEntry
	headMu        sync.Mutex
	heads         map[int64]*headEntry
	headOrder     []int64
	lyricsMu      sync.Mutex
	lyricsCache   map[int64]lyricsCacheEntry
	dirMu         sync.Mutex
	dirCache      map[string]dirCacheEntry
	coverMu       sync.Mutex
	coverCache    map[int64]coverCacheEntry
	coverLocks    sync.Map
	metricMu      sync.Mutex
	metrics       []PlaybackMetric
	activeStreams atomic.Int64
}

// New returns a library service.
func New(db *sql.DB, cfg *config.Config, lg *logx.Store) *Service {
	return &Service{
		db: db, cfg: cfg, keys: cfg.SecretKey, scan: newScanState(),
		trans: newTranscodeState(cfg.MaxTranscodes), log: lg,
		srcCache: map[int64]cachedSource{}, davClients: map[int64]*davClientEntry{},
		heads: map[int64]*headEntry{}, lyricsCache: map[int64]lyricsCacheEntry{},
		dirCache: map[string]dirCacheEntry{}, coverCache: map[int64]coverCacheEntry{},
	}
}

func (s *Service) scanSourceRow(sc interface{ Scan(...any) error }) (Source, error) {
	var src Source
	var enabled, allowCache, allowTranscode int
	var lastScan sql.NullInt64
	err := sc.Scan(&src.ID, &src.Name, &src.Type, &src.RootPath, &src.URL, &src.Username, &src.passwordEnc,
		&src.RemotePath, &src.ScanInterval, &enabled, &allowCache, &allowTranscode,
		&src.Status, &src.StatusMessage, &lastScan, &src.LastScanError, &src.CreatedAt, &src.UpdatedAt)
	if err != nil {
		return src, err
	}
	src.Enabled = enabled != 0
	src.AllowCache = allowCache != 0
	src.AllowTranscode = allowTranscode != 0
	src.HasPassword = src.passwordEnc != ""
	src.LastScanAt = lastScan.Int64
	return src, nil
}

const sourceCols = `id, name, type, root_path, url, username, password_enc, remote_path, scan_interval, enabled, allow_cache, allow_transcode, status, status_message, last_scan_at, last_scan_error, created_at, updated_at`

// ListSources returns every configured source.
func (s *Service) ListSources() ([]Source, error) {
	rows, err := s.db.Query(`SELECT ` + sourceCols + ` FROM sources ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Source{}
	for rows.Next() {
		src, err := s.scanSourceRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, src)
	}
	return out, rows.Err()
}

// GetSource loads one source by id.
func (s *Service) GetSource(id int64) (Source, error) {
	row := s.db.QueryRow(`SELECT `+sourceCols+` FROM sources WHERE id = ?`, id)
	src, err := s.scanSourceRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return src, errors.New("曲源不存在")
	}
	return src, err
}

// SourcePassword decrypts the stored WebDAV password.
func (s *Service) SourcePassword(src Source) (string, error) {
	if src.passwordEnc == "" {
		return "", nil
	}
	return auth.DecryptString(s.keys, src.passwordEnc)
}

func (s *Service) validateSource(src *Source) error {
	src.Name = strings.TrimSpace(src.Name)
	if src.Name == "" {
		return errors.New("请填写曲源名称")
	}
	if src.Type != "local" && src.Type != "webdav" {
		return errors.New("曲源类型无效")
	}
	if src.ScanInterval < 0 {
		src.ScanInterval = 0
	}
	if src.Type == "local" {
		src.RootPath = strings.TrimSpace(src.RootPath)
		if src.RootPath == "" {
			return errors.New("请填写本地目录路径")
		}
		if !strings.HasPrefix(src.RootPath, "/") {
			return errors.New("本地目录需使用绝对路径")
		}
		src.URL, src.Username, src.passwordEnc, src.RemotePath = "", "", "", ""
	} else {
		src.URL = strings.TrimRight(strings.TrimSpace(src.URL), "/")
		if err := validateRemoteURL(src.URL); err != nil {
			return err
		}
		src.RemotePath = strings.TrimSpace(src.RemotePath)
		if src.RemotePath == "" {
			src.RemotePath = "/"
		}
		if !strings.HasPrefix(src.RemotePath, "/") {
			src.RemotePath = "/" + src.RemotePath
		}
		if err := validateRemotePath(src.RemotePath); err != nil {
			return err
		}
		src.Username = strings.TrimSpace(src.Username)
		if len(src.Username) > 128 {
			return errors.New("WebDAV 用户名过长")
		}
		if len(src.Password) > 512 {
			return errors.New("WebDAV 密码过长")
		}
		src.RootPath = ""
	}
	return nil
}

// validateRemoteURL rejects malformed or unsafe WebDAV endpoints. Credentials
// must be supplied through the dedicated fields so they never end up in logs or
// in the URL stored in the database.
func validateRemoteURL(raw string) error {
	if raw == "" {
		return errors.New("请填写 WebDAV 地址")
	}
	if strings.ContainsAny(raw, "\r\n\t ") {
		return errors.New("WebDAV 地址包含非法字符")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("WebDAV 地址格式不正确")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("WebDAV 地址需以 http:// 或 https:// 开头")
	}
	if u.Host == "" || u.Hostname() == "" {
		return errors.New("WebDAV 地址缺少主机名")
	}
	if u.User != nil {
		return errors.New("请不要在地址中填写账号密码，改用下方的用户名与密码字段")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return errors.New("WebDAV 地址不能包含查询参数或锚点")
	}
	return nil
}

// validateRemotePath rejects traversal segments in the configured remote root.
func validateRemotePath(p string) error {
	if strings.ContainsAny(p, "\r\n\t\\") {
		return errors.New("WebDAV 路径包含非法字符")
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." || seg == "." {
			return errors.New("WebDAV 路径不能包含 . 或 .. 片段")
		}
	}
	return nil
}

// CreateSource inserts a new source.
func (s *Service) CreateSource(src Source) (Source, error) {
	if err := s.validateSource(&src); err != nil {
		return src, err
	}
	if src.Password != "" {
		enc, err := auth.EncryptString(s.keys, src.Password)
		if err != nil {
			return src, err
		}
		src.passwordEnc = enc
	}
	now := time.Now().UnixMilli()
	res, err := s.db.Exec(`INSERT INTO sources(name, type, root_path, url, username, password_enc, remote_path, scan_interval, enabled, allow_cache, allow_transcode, status, status_message, created_at, updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		src.Name, src.Type, src.RootPath, src.URL, src.Username, src.passwordEnc, src.RemotePath, src.ScanInterval,
		boolInt(src.Enabled), boolInt(src.AllowCache), boolInt(src.AllowTranscode), "unknown", "", now, now)
	if err != nil {
		return src, err
	}
	id, _ := res.LastInsertId()
	s.invalidateSource(id)
	return s.GetSource(id)
}

// UpdateSource changes an existing source. An empty Password keeps the stored
// credential unchanged.
func (s *Service) UpdateSource(src Source) (Source, error) {
	cur, err := s.GetSource(src.ID)
	if err != nil {
		return src, err
	}
	if err := s.validateSource(&src); err != nil {
		return src, err
	}
	enc := cur.passwordEnc
	if src.Type == "local" {
		enc = ""
	} else if src.Password != "" {
		if enc, err = auth.EncryptString(s.keys, src.Password); err != nil {
			return src, err
		}
	}
	_, err = s.db.Exec(`UPDATE sources SET name=?, type=?, root_path=?, url=?, username=?, password_enc=?, remote_path=?, scan_interval=?, enabled=?, allow_cache=?, allow_transcode=?, updated_at=? WHERE id=?`,
		src.Name, src.Type, src.RootPath, src.URL, src.Username, enc, src.RemotePath, src.ScanInterval,
		boolInt(src.Enabled), boolInt(src.AllowCache), boolInt(src.AllowTranscode), time.Now().UnixMilli(), src.ID)
	if err != nil {
		return src, err
	}
	s.invalidateSource(src.ID)
	return s.GetSource(src.ID)
}

// DeleteSource removes a source configuration together with its track records.
// Original media files are never touched.
func (s *Service) DeleteSource(id int64) error {
	res, err := s.db.Exec(`DELETE FROM sources WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return errors.New("曲源不存在")
	}
	_, _ = s.db.Exec(`DELETE FROM artists WHERE id NOT IN (SELECT DISTINCT artist_id FROM tracks WHERE artist_id IS NOT NULL)`)
	_, _ = s.db.Exec(`DELETE FROM albums WHERE id NOT IN (SELECT DISTINCT album_id FROM tracks WHERE album_id IS NOT NULL)`)
	s.invalidateSource(id)
	return nil
}

// SetSourceEnabled toggles a source and clears or keeps its status.
func (s *Service) SetSourceEnabled(id int64, enabled bool) error {
	_, err := s.db.Exec(`UPDATE sources SET enabled = ?, updated_at = ? WHERE id = ?`, boolInt(enabled), time.Now().UnixMilli(), id)
	if err == nil {
		s.invalidateSource(id)
	}
	return err
}

// UpdateSourceStatus records the outcome of a connection test or scan.
func (s *Service) UpdateSourceStatus(id int64, status, msg string) {
	_, _ = s.db.Exec(`UPDATE sources SET status = ?, status_message = ?, updated_at = ? WHERE id = ?`, status, msg, time.Now().UnixMilli(), id)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

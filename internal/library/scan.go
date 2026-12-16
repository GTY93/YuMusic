package library

import (
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/studio-b12/gowebdav"
)

// ScanJob describes one scan run for progress reporting.
type ScanJob struct {
	ID         int64  `json:"id"`
	SourceID   int64  `json:"sourceId"`
	SourceName string `json:"sourceName"`
	Status     string `json:"status"`
	StartedAt  int64  `json:"startedAt"`
	FinishedAt int64  `json:"finishedAt"`
	Total      int    `json:"total"`
	Processed  int    `json:"processed"`
	Added      int    `json:"added"`
	Updated    int    `json:"updated"`
	Removed    int    `json:"removed"`
	Failed     int    `json:"failed"`
	Message    string `json:"message"`
	Log        string `json:"log,omitempty"`
}

// scanState tracks running scans and serialises metadata writes.
type scanState struct {
	mu       sync.Mutex
	scanning map[int64]bool
	sem      chan struct{} // limits concurrent ffprobe/ffmpeg during scans
}

func newScanState() *scanState {
	return &scanState{scanning: map[int64]bool{}, sem: make(chan struct{}, 2)}
}

// TestSource checks that a source is reachable and counts audio files.
func (s *Service) TestSource(ctx context.Context, src Source) (string, int, error) {
	if err := s.validateSource(&src); err != nil {
		return "", 0, err
	}
	if src.Type == "local" {
		info, err := os.Stat(src.RootPath)
		if err != nil {
			return "", 0, fmt.Errorf("无法访问目录：%v", err)
		}
		if !info.IsDir() {
			return "", 0, errors.New("路径不是目录")
		}
		count := 0
		_ = filepath.WalkDir(src.RootPath, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if !d.IsDir() && IsAudioFile(p) {
				count++
			}
			return nil
		})
		return fmt.Sprintf("目录可读，发现 %d 个音频文件", count), count, nil
	}
	pw := src.Password
	if pw == "" {
		if cur, err := s.GetSource(src.ID); err == nil {
			pw, _ = s.SourcePassword(cur)
		}
	}
	client := newDavClient(src.URL, src.Username, pw)
	type davResult struct {
		count int
		err   error
	}
	done := make(chan davResult, 1)
	go func() {
		count := 0
		err := davWalk(client, src.RemotePath, func(p string, info os.FileInfo) error {
			if IsAudioFile(p) {
				count++
			}
			return nil
		})
		done <- davResult{count, err}
	}()
	select {
	case <-ctx.Done():
		return "", 0, errors.New("连接超时")
	case r := <-done:
		if r.err != nil {
			return "", 0, fmt.Errorf("WebDAV 连接失败：%v", r.err)
		}
		return fmt.Sprintf("WebDAV 连接成功，发现 %d 个音频文件", r.count), r.count, nil
	}
}

// StartScan queues an asynchronous scan and returns the job id.
func (s *Service) StartScan(sourceID int64) (int64, error) {
	src, err := s.GetSource(sourceID)
	if err != nil {
		return 0, err
	}
	if !src.Enabled {
		return 0, errors.New("曲源已停用，请先启用")
	}
	s.scan.mu.Lock()
	if s.scan.scanning[sourceID] {
		s.scan.mu.Unlock()
		return 0, errors.New("该曲源正在扫描中")
	}
	now := time.Now().UnixMilli()
	res, err := s.db.Exec(`INSERT INTO scan_jobs(source_id, status, started_at, message) VALUES(?, 'running', ?, '准备扫描')`, sourceID, now)
	if err != nil {
		s.scan.mu.Unlock()
		return 0, err
	}
	jobID, _ := res.LastInsertId()
	s.scan.scanning[sourceID] = true
	s.scan.mu.Unlock()
	go func() {
		defer func() {
			s.scan.mu.Lock()
			delete(s.scan.scanning, sourceID)
			s.scan.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Hour)
		defer cancel()
		s.runScan(ctx, src, jobID)
	}()
	return jobID, nil
}

// IsScanning reports whether a source is currently being scanned.
func (s *Service) IsScanning(sourceID int64) bool {
	s.scan.mu.Lock()
	defer s.scan.mu.Unlock()
	return s.scan.scanning[sourceID]
}

// LatestJob returns the most recent scan job for a source (or all sources).
func (s *Service) LatestJob(sourceID int64) (ScanJob, error) {
	q := `SELECT j.id, j.source_id, COALESCE(s.name,''), j.status, j.started_at, COALESCE(j.finished_at,0), j.total, j.processed, j.added, j.updated, j.removed, j.failed, j.message, j.log
		FROM scan_jobs j LEFT JOIN sources s ON s.id = j.source_id `
	var row *sql.Row
	if sourceID > 0 {
		row = s.db.QueryRow(q+`WHERE j.source_id = ? ORDER BY j.id DESC LIMIT 1`, sourceID)
	} else {
		row = s.db.QueryRow(q + `ORDER BY j.id DESC LIMIT 1`)
	}
	return scanJobRow(row)
}

// ListJobs returns recent scan jobs.
func (s *Service) ListJobs(sourceID int64, limit int) ([]ScanJob, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	q := `SELECT j.id, j.source_id, COALESCE(s.name,''), j.status, j.started_at, COALESCE(j.finished_at,0), j.total, j.processed, j.added, j.updated, j.removed, j.failed, j.message, j.log
		FROM scan_jobs j LEFT JOIN sources s ON s.id = j.source_id `
	args := []any{}
	if sourceID > 0 {
		q += `WHERE j.source_id = ? `
		args = append(args, sourceID)
	}
	q += `ORDER BY j.id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ScanJob{}
	for rows.Next() {
		j, err := scanJobRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

func scanJobRow(sc interface{ Scan(...any) error }) (ScanJob, error) {
	var j ScanJob
	err := sc.Scan(&j.ID, &j.SourceID, &j.SourceName, &j.Status, &j.StartedAt, &j.FinishedAt, &j.Total, &j.Processed, &j.Added, &j.Updated, &j.Removed, &j.Failed, &j.Message, &j.Log)
	return j, err
}

type scanCounters struct {
	total, processed, added, updated, removed, failed int
	logs                                              []string
}

func (c *scanCounters) logf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if len(c.logs) < 60 {
		c.logs = append(c.logs, msg)
	}
}

func (s *Service) progress(jobID int64, c *scanCounters, msg string, done bool) {
	logText := strings.Join(c.logs, "\n")
	if len(logText) > 8000 {
		logText = logText[len(logText)-8000:]
	}
	if done {
		_, _ = s.db.Exec(`UPDATE scan_jobs SET processed=?, added=?, updated=?, removed=?, failed=?, total=?, message=?, log=? WHERE id=?`,
			c.processed, c.added, c.updated, c.removed, c.failed, c.total, msg, logText, jobID)
		return
	}
	_, _ = s.db.Exec(`UPDATE scan_jobs SET processed=?, added=?, updated=?, removed=?, failed=?, total=?, message=?, log=? WHERE id=?`,
		c.processed, c.added, c.updated, c.removed, c.failed, c.total, msg, logText, jobID)
}

func (s *Service) runScan(ctx context.Context, src Source, jobID int64) {
	c := &scanCounters{}
	start := time.Now()
	var err error
	if src.Type == "local" {
		err = s.scanLocal(ctx, src, jobID, c)
	} else {
		err = s.scanWebDAV(ctx, src, jobID, c)
	}
	now := time.Now().UnixMilli()
	if err != nil {
		c.logf("扫描失败：%v", err)
		s.progress(jobID, c, "扫描失败", true)
		_, _ = s.db.Exec(`UPDATE scan_jobs SET status='failed', finished_at=?, message=? WHERE id=?`, now, truncateStr(err.Error(), 300), jobID)
		_, _ = s.db.Exec(`UPDATE sources SET last_scan_at=?, last_scan_error=?, status='error', status_message=?, updated_at=? WHERE id=?`, now, truncateStr(err.Error(), 300), truncateStr(err.Error(), 200), now, src.ID)
		s.log.Write("error", "scan", fmt.Sprintf("曲源「%s」扫描失败：%v", src.Name, err))
		return
	}
	msg := fmt.Sprintf("完成：新增 %d，更新 %d，失效 %d，失败 %d，用时 %s", c.added, c.updated, c.removed, c.failed, time.Since(start).Round(time.Second))
	s.progress(jobID, c, msg, true)
	_, _ = s.db.Exec(`UPDATE scan_jobs SET status='done', finished_at=? WHERE id=?`, now, jobID)
	_, _ = s.db.Exec(`UPDATE sources SET last_scan_at=?, last_scan_error='', status='ok', status_message=?, updated_at=? WHERE id=?`, now, msg, now, src.ID)
	s.log.Write("info", "scan", fmt.Sprintf("曲源「%s」%s", src.Name, msg))
}

type existingTrack struct {
	id         int64
	size       int64
	mtime      int64
	available  bool
	coverFile  string
	metaLocked bool
}

func (s *Service) loadExisting(sourceID int64) (map[string]existingTrack, error) {
	rows, err := s.db.Query(`SELECT path, id, size, mtime, available, cover_file, meta_locked FROM tracks WHERE source_id = ?`, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[string]existingTrack{}
	for rows.Next() {
		var p string
		var e existingTrack
		var avail, locked int
		if err := rows.Scan(&p, &e.id, &e.size, &e.mtime, &avail, &e.coverFile, &locked); err != nil {
			return nil, err
		}
		e.available = avail != 0
		e.metaLocked = locked != 0
		m[p] = e
	}
	return m, rows.Err()
}

func (s *Service) scanLocal(ctx context.Context, src Source, jobID int64, c *scanCounters) error {
	if _, err := os.Stat(src.RootPath); err != nil {
		return fmt.Errorf("无法访问目录：%v", err)
	}
	existing, err := s.loadExisting(src.ID)
	if err != nil {
		return err
	}
	type fileEntry struct {
		abs, rel string
		size     int64
		mtime    int64
	}
	var files []fileEntry
	walkErr := filepath.WalkDir(src.RootPath, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			c.logf("跳过无法读取的路径：%s", p)
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") && p != src.RootPath {
				return filepath.SkipDir
			}
			return nil
		}
		if !IsAudioFile(p) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(src.RootPath, p)
		if err != nil {
			return nil
		}
		files = append(files, fileEntry{abs: p, rel: filepath.ToSlash(rel), size: info.Size(), mtime: info.ModTime().UnixMilli()})
		return nil
	})
	if walkErr != nil {
		return walkErr
	}
	c.total = len(files)
	seen := make(map[string]bool, len(files))
	s.progress(jobID, c, "扫描本地目录", false)

	for i, f := range files {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		seen[f.rel] = true
		ex, ok := existing[f.rel]
		if ok && ex.available && ex.size == f.size && ex.mtime == f.mtime {
			c.processed++
			if i%20 == 0 {
				s.progress(jobID, c, "扫描本地目录", false)
			}
			continue
		}
		probe, err := Probe(ctx, f.abs, nil)
		if err != nil {
			// Unreadable or damaged file: still register it with filename based
			// metadata so the admin can see it, but count it as a failure.
			c.failed++
			c.logf("读取元数据失败：%s（%v）", f.rel, err)
			probe = ProbeResult{}
		}
		coverFile := ""
		if probe.HasCover {
			name := coverName(src.ID, f.rel)
			out := filepath.Join(s.cfg.DataDir, "covers", name)
			if err := ExtractCover(ctx, f.abs, out, nil); err == nil {
				coverFile = name
			}
		} else if ex.coverFile != "" {
			coverFile = ex.coverFile
		}
		if err := s.upsertTrack(src, f.rel, f.size, f.mtime, "", probe, coverFile, !ok); err != nil {
			c.failed++
			c.logf("写入曲目失败：%s（%v）", f.rel, err)
		} else if !ok {
			c.added++
		} else {
			c.updated++
		}
		c.processed++
		if i%3 == 0 || i == len(files)-1 {
			s.progress(jobID, c, "扫描本地目录", false)
		}
	}

	// Files that disappeared are marked unavailable, never deleted, so that
	// reconnecting a drive restores the original records.
	for rel, ex := range existing {
		if seen[rel] || !ex.available {
			continue
		}
		if _, err := s.db.Exec(`UPDATE tracks SET available = 0, updated_at = ? WHERE id = ?`, time.Now().UnixMilli(), ex.id); err == nil {
			c.removed++
		}
	}
	s.refreshAlbumCovers()
	return nil
}

func (s *Service) scanWebDAV(ctx context.Context, src Source, jobID int64, c *scanCounters) error {
	pw, err := s.SourcePassword(src)
	if err != nil {
		return errors.New("无法解密 WebDAV 凭据")
	}
	client := newDavClient(src.URL, src.Username, pw)
	type davEntry struct {
		rel   string
		full  string
		size  int64
		mtime int64
		etag  string
	}
	files := []davEntry{}
	s.progress(jobID, c, "连接 WebDAV", false)
	err = davWalk(client, src.RemotePath, func(p string, info os.FileInfo) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !IsAudioFile(p) {
			return nil
		}
		rel := strings.TrimPrefix(p, strings.TrimSuffix(src.RemotePath, "/"))
		rel = strings.TrimPrefix(path.Clean("/"+rel), "/")
		etag := ""
		if e, ok := info.(interface{ ETag() string }); ok {
			etag = e.ETag()
		}
		files = append(files, davEntry{rel: rel, full: p, size: info.Size(), mtime: info.ModTime().UnixMilli(), etag: etag})
		return nil
	})
	if err != nil {
		return fmt.Errorf("读取远程目录失败：%v", err)
	}
	existing, err := s.loadExisting(src.ID)
	if err != nil {
		return err
	}
	c.total = len(files)
	s.progress(jobID, c, "扫描 WebDAV 曲库", false)
	headers := basicHeaders(src.Username, pw)
	seen := make(map[string]bool, len(files))
	for i, f := range files {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		seen[f.rel] = true
		ex, ok := existing[f.rel]
		if ok && ex.available && ex.size == f.size && ex.mtime == f.mtime {
			c.processed++
			continue
		}
		remoteURL := joinURL(src.URL, src.RemotePath, f.rel)
		probe, err := Probe(ctx, remoteURL, headers)
		if err != nil {
			c.failed++
			c.logf("远程元数据读取失败：%s（%v）", f.rel, err)
			probe = ProbeResult{}
		}
		if err := s.upsertTrack(src, f.rel, f.size, f.mtime, f.etag, probe, "", !ok); err != nil {
			c.failed++
			c.logf("写入曲目失败：%s（%v）", f.rel, err)
		} else if !ok {
			c.added++
		} else {
			c.updated++
		}
		c.processed++
		if i%5 == 0 || i == len(files)-1 {
			s.progress(jobID, c, "扫描 WebDAV 曲库", false)
		}
	}
	for rel, ex := range existing {
		if seen[rel] || !ex.available {
			continue
		}
		if _, err := s.db.Exec(`UPDATE tracks SET available = 0, updated_at = ? WHERE id = ?`, time.Now().UnixMilli(), ex.id); err == nil {
			c.removed++
		}
	}
	return nil
}

func newDavClient(baseURL, user, pass string) *gowebdav.Client {
	c := gowebdav.NewClient(baseURL, user, pass)
	c.SetTransport(newHTTPTransport())
	return c
}

func basicHeaders(user, pass string) map[string]string {
	if user == "" && pass == "" {
		return nil
	}
	return map[string]string{"Authorization": "Basic " + basicAuth(user, pass)}
}

func basicAuth(user, pass string) string {
	return base64Encode(user + ":" + pass)
}

func joinURL(base, remotePath, rel string) string {
	u := strings.TrimRight(base, "/")
	segs := strings.Split(strings.Trim(remotePath, "/")+"/"+rel, "/")
	out := make([]string, 0, len(segs))
	for _, s := range segs {
		if s == "" {
			continue
		}
		out = append(out, url.PathEscape(s))
	}
	return u + "/" + strings.Join(out, "/")
}

func coverName(sourceID int64, rel string) string {
	h := sha1.Sum([]byte(fmt.Sprintf("%d:%s", sourceID, rel)))
	return hex.EncodeToString(h[:]) + ".jpg"
}

// upsertTrack inserts or updates a track and links its artist and album.
func (s *Service) upsertTrack(src Source, rel string, size, mtime int64, etag string, pr ProbeResult, coverFile string, isNew bool) error {
	dir := path.Dir(rel)
	if dir == "." {
		dir = ""
	}
	base := path.Base(rel)
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(base), "."))
	title := strings.TrimSpace(pr.Title)
	if title == "" {
		title = strings.TrimSuffix(base, filepath.Ext(base))
	}
	artistName := strings.TrimSpace(pr.Artist)
	if artistName == "" {
		artistName = "未知歌手"
	}
	albumArtist := strings.TrimSpace(pr.AlbumArtist)
	if albumArtist == "" {
		albumArtist = artistName
	}
	albumTitle := strings.TrimSpace(pr.Album)
	if albumTitle == "" {
		if dir != "" {
			albumTitle = path.Base(dir)
		} else {
			albumTitle = "未知专辑"
		}
	}
	artistID, err := s.ensureArtist(artistName, pr.Genre)
	if err != nil {
		return err
	}
	albumID, err := s.ensureAlbum(albumTitle, artistID, albumArtist, pr.Year)
	if err != nil {
		return err
	}
	now := time.Now().UnixMilli()
	_, err = s.db.Exec(`INSERT INTO tracks(source_id, path, rel_dir, filename, title, artist, artist_id, album, album_id, album_artist, genre, year, track_no, disc_no, duration_ms, format, ext, bitrate, sample_rate, bits_per_sample, size, mtime, etag, cover_file, lyrics_embedded, available, meta_locked, added_at, updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,1,0,?,?)
		ON CONFLICT(source_id, path) DO UPDATE SET
			rel_dir=excluded.rel_dir, filename=excluded.filename,
			title=CASE WHEN tracks.meta_locked=1 THEN tracks.title ELSE excluded.title END,
			artist=CASE WHEN tracks.meta_locked=1 THEN tracks.artist ELSE excluded.artist END,
			artist_id=CASE WHEN tracks.meta_locked=1 THEN tracks.artist_id ELSE excluded.artist_id END,
			album=CASE WHEN tracks.meta_locked=1 THEN tracks.album ELSE excluded.album END,
			album_id=CASE WHEN tracks.meta_locked=1 THEN tracks.album_id ELSE excluded.album_id END,
			album_artist=CASE WHEN tracks.meta_locked=1 THEN tracks.album_artist ELSE excluded.album_artist END,
			genre=CASE WHEN tracks.meta_locked=1 THEN tracks.genre ELSE excluded.genre END,
			year=CASE WHEN tracks.meta_locked=1 THEN tracks.year ELSE excluded.year END,
			track_no=CASE WHEN tracks.meta_locked=1 THEN tracks.track_no ELSE excluded.track_no END,
			disc_no=CASE WHEN tracks.meta_locked=1 THEN tracks.disc_no ELSE excluded.disc_no END,
			duration_ms=excluded.duration_ms, format=excluded.format, ext=excluded.ext,
			bitrate=excluded.bitrate, sample_rate=excluded.sample_rate, bits_per_sample=excluded.bits_per_sample,
			size=excluded.size, mtime=excluded.mtime, etag=excluded.etag,
			cover_file=CASE WHEN excluded.cover_file <> '' THEN excluded.cover_file ELSE tracks.cover_file END,
			lyrics_embedded=excluded.lyrics_embedded,
			available=1, updated_at=excluded.updated_at`,
		src.ID, rel, dir, base, title, artistName, artistID, albumTitle, albumID, albumArtist, pr.Genre, pr.Year, pr.TrackNo, pr.DiscNo,
		pr.DurationMs, strings.ToUpper(ext), ext, pr.Bitrate, pr.SampleRate, pr.BitsPerSample, size, mtime, etag, coverFile, pr.Lyrics, now, now)
	if err != nil {
		return err
	}
	if coverFile != "" {
		_, _ = s.db.Exec(`UPDATE albums SET cover_file = ? WHERE id = ? AND (cover_file = '' OR cover_file IS NULL)`, coverFile, albumID)
	}
	return nil
}

func (s *Service) ensureArtist(name, genre string) (int64, error) {
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "" {
		key = "未知歌手"
	}
	_, err := s.db.Exec(`INSERT INTO artists(name, sort_name, genre, created_at) VALUES(?,?,?,?) ON CONFLICT(sort_name) DO NOTHING`, name, key, genre, time.Now().UnixMilli())
	if err != nil {
		return 0, err
	}
	if genre != "" {
		_, _ = s.db.Exec(`UPDATE artists SET genre = ? WHERE sort_name = ? AND genre = ''`, genre, key)
	}
	var id int64
	err = s.db.QueryRow(`SELECT id FROM artists WHERE sort_name = ?`, key).Scan(&id)
	return id, err
}

func (s *Service) ensureAlbum(title string, artistID int64, artistName string, year int) (int64, error) {
	key := strings.ToLower(strings.TrimSpace(title)) + "\x00" + strings.ToLower(strings.TrimSpace(artistName))
	_, err := s.db.Exec(`INSERT INTO albums(title, artist_id, artist_name, year, album_key, created_at) VALUES(?,?,?,?,?,?) ON CONFLICT(album_key) DO NOTHING`,
		title, artistID, artistName, year, key, time.Now().UnixMilli())
	if err != nil {
		return 0, err
	}
	if year > 0 {
		_, _ = s.db.Exec(`UPDATE albums SET year = ? WHERE album_key = ? AND year = 0`, year, key)
	}
	var id int64
	err = s.db.QueryRow(`SELECT id FROM albums WHERE album_key = ?`, key).Scan(&id)
	return id, err
}

// refreshAlbumCovers copies a track cover to albums that have none yet.
func (s *Service) refreshAlbumCovers() {
	_, _ = s.db.Exec(`UPDATE albums SET cover_file = (SELECT t.cover_file FROM tracks t WHERE t.album_id = albums.id AND t.cover_file <> '' AND t.available = 1 LIMIT 1)
		WHERE (cover_file = '' OR cover_file IS NULL) AND EXISTS (SELECT 1 FROM tracks t WHERE t.album_id = albums.id AND t.cover_file <> '' AND t.available = 1)`)
}

// CleanupUnavailable deletes track records that are unavailable and have been
// seen as missing. Original files are never deleted.
func (s *Service) CleanupUnavailable() (int64, error) {
	res, err := s.db.Exec(`DELETE FROM tracks WHERE available = 0`)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	_, _ = s.db.Exec(`DELETE FROM artists WHERE id NOT IN (SELECT DISTINCT artist_id FROM tracks WHERE artist_id IS NOT NULL)`)
	_, _ = s.db.Exec(`DELETE FROM albums WHERE id NOT IN (SELECT DISTINCT album_id FROM tracks WHERE album_id IS NOT NULL)`)
	slog.Info("cleaned unavailable track records", "count", n)
	return n, nil
}

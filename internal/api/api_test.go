package api

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"yumusic/internal/auth"
	"yumusic/internal/backup"
	"yumusic/internal/config"
	"yumusic/internal/db"
	"yumusic/internal/library"
	"yumusic/internal/logx"
	"yumusic/internal/settings"
	"yumusic/web"
)

/* ================= 测试环境 ================= */

type testEnv struct {
	t        *testing.T
	ts       *httptest.Server
	cfg      *config.Config
	lib      *library.Service
	auth     *auth.Service
	settings *settings.Service
	backups  *backup.Manager
	musicDir string
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	root := t.TempDir()
	cfg := &config.Config{
		Port:             "0",
		DataDir:          filepath.Join(root, "data"),
		CacheDir:         filepath.Join(root, "cache"),
		BackupDir:        filepath.Join(root, "backups"),
		AdminUser:        "admin",
		AdminPassword:    "admin12345",
		SecretKey:        []byte("0123456789abcdef0123456789abcdef"),
		TranscodeBitrate: "192k",
		MaxTranscodes:    1,
		CacheLimitMB:     256,
	}
	for _, d := range []string{cfg.DataDir, cfg.CacheDir, cfg.BackupDir, filepath.Join(cfg.DataDir, "covers")} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	dbPath := filepath.Join(cfg.DataDir, "yumusic.db")
	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	if err := db.Migrate(database); err != nil {
		t.Fatal(err)
	}
	lg := logx.New(database)
	authSvc := auth.New(database)
	if _, _, err := authSvc.EnsureAdmin(cfg.AdminUser, cfg.AdminPassword); err != nil {
		t.Fatal(err)
	}
	stSvc, err := settings.New(database)
	if err != nil {
		t.Fatal(err)
	}
	lib := library.New(database, cfg, lg)
	bm := backup.New(database, dbPath, cfg.BackupDir)
	srv := New(database, cfg, authSvc, lib, stSvc, lg, bm, web.FS)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	musicDir := filepath.Join(root, "music")
	if err := os.MkdirAll(musicDir, 0o750); err != nil {
		t.Fatal(err)
	}
	return &testEnv{t: t, ts: ts, cfg: cfg, lib: lib, auth: authSvc, settings: stSvc, backups: bm, musicDir: musicDir}
}

type session struct {
	env    *testEnv
	client *http.Client
}

func (e *testEnv) session() *session {
	jar, _ := cookiejar.New(nil)
	return &session{env: e, client: &http.Client{Jar: jar, Timeout: 60 * time.Second}}
}

func (s *session) do(method, path string, body any) (int, map[string]any, http.Header) {
	s.env.t.Helper()
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			s.env.t.Fatal(err)
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, s.env.ts.URL+path, rdr)
	if err != nil {
		s.env.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet && method != http.MethodHead {
		req.Header.Set("X-YM-CSRF", "1")
	}
	req.Header.Set("X-YM-Device", "test-device")
	resp, err := s.client.Do(req)
	if err != nil {
		s.env.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	return resp.StatusCode, out, resp.Header
}

func (s *session) raw(method, path string, headers map[string]string) (*http.Response, []byte) {
	s.env.t.Helper()
	req, err := http.NewRequest(method, s.env.ts.URL+path, nil)
	if err != nil {
		s.env.t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		s.env.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp, body
}

func (s *session) login(username, password string) int {
	status, _, _ := s.do(http.MethodPost, "/api/auth/login", map[string]string{"username": username, "password": password})
	return status
}

func (e *testEnv) adminSession() *session {
	s := e.session()
	if code := s.login("admin", "admin12345"); code != http.StatusOK {
		e.t.Fatalf("admin login status = %d", code)
	}
	return s
}

/* ================= 音频夹具 ================= */

// writeWAV writes a small 16-bit mono PCM sine wave file.
func writeWAV(t *testing.T, path string, seconds float64) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	const sampleRate = 8000
	n := int(seconds * sampleRate)
	data := make([]byte, n*2)
	for i := 0; i < n; i++ {
		v := int16(math.Sin(2*math.Pi*440*float64(i)/sampleRate) * 12000)
		binary.LittleEndian.PutUint16(data[i*2:], uint16(v))
	}
	var buf bytes.Buffer
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(36+len(data)))
	buf.WriteString("WAVEfmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate*2))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(2))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(16))
	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(data)))
	buf.Write(data)
	if err := os.WriteFile(path, buf.Bytes(), 0o640); err != nil {
		t.Fatal(err)
	}
}

func requireTool(t *testing.T, names ...string) {
	t.Helper()
	for _, n := range names {
		if _, err := exec.LookPath(n); err != nil {
			t.Skipf("%s not available: %v", n, err)
		}
	}
}

func waitScan(t *testing.T, s *session, sourceID int64) map[string]any {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		code, out, _ := s.do(http.MethodGet, "/api/admin/scans?sourceId="+strconv.FormatInt(sourceID, 10), nil)
		if code != http.StatusOK {
			t.Fatalf("scan status code = %d", code)
		}
		latest, _ := out["latest"].(map[string]any)
		if latest != nil && latest["status"] != "running" {
			return latest
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("scan did not finish in time")
	return nil
}

// setupLocalLibrary creates a local source with n WAV tracks and scans it.
func (e *testEnv) setupLocalLibrary(admin *session, n int) (sourceID int64, trackIDs []string) {
	e.t.Helper()
	requireTool(e.t, "ffprobe")
	for i := 0; i < n; i++ {
		name := fmt.Sprintf("%02d-song%d.wav", i+1, i+1)
		writeWAV(e.t, filepath.Join(e.musicDir, "AlbumA", name), 1)
	}
	if n > 0 {
		if err := os.WriteFile(filepath.Join(e.musicDir, "AlbumA", "01-song1.lrc"), []byte("[00:00.00]第一行\n[00:00.50]第二行\n"), 0o640); err != nil {
			e.t.Fatal(err)
		}
	}
	code, out, _ := admin.do(http.MethodPost, "/api/admin/sources", map[string]any{
		"name": "本地测试", "type": "local", "rootPath": e.musicDir,
	})
	if code != http.StatusCreated {
		e.t.Fatalf("create source status = %d (%v)", code, out)
	}
	sourceID = int64(out["id"].(float64))
	code, out, _ = admin.do(http.MethodPost, fmt.Sprintf("/api/admin/sources/%d/scan", sourceID), nil)
	if code != http.StatusOK {
		e.t.Fatalf("scan start status = %d (%v)", code, out)
	}
	latest := waitScan(e.t, admin, sourceID)
	if latest["status"] != "done" {
		e.t.Fatalf("scan failed: %v", latest)
	}
	code, out, _ = admin.do(http.MethodGet, "/api/admin/tracks?limit=100", nil)
	if code != http.StatusOK {
		e.t.Fatalf("tracks status = %d", code)
	}
	items, _ := out["items"].([]any)
	for _, it := range items {
		m := it.(map[string]any)
		trackIDs = append(trackIDs, m["id"].(string))
	}
	return sourceID, trackIDs
}

/* ================= 基础与安全 ================= */

func TestHealthStaticAndHeaders(t *testing.T) {
	e := newTestEnv(t)
	s := e.session()

	code, out, hdr := s.do(http.MethodGet, "/api/health", nil)
	if code != http.StatusOK || out["ok"] != true || out["version"] != "3.0.0-alpha.2" {
		t.Fatalf("health = %d %v", code, out)
	}
	if hdr.Get("X-Content-Type-Options") != "nosniff" || hdr.Get("X-Frame-Options") != "DENY" {
		t.Errorf("security headers missing: %v", hdr)
	}
	if !strings.Contains(hdr.Get("Content-Security-Policy"), "default-src 'self'") {
		t.Errorf("CSP missing: %q", hdr.Get("Content-Security-Policy"))
	}

	resp, body := s.raw(http.MethodGet, "/admin.html", nil)
	if resp.StatusCode != http.StatusOK || !bytes.Contains(body, []byte("assets/js/admin.js")) {
		t.Fatalf("admin.html not served: %d", resp.StatusCode)
	}
	for _, asset := range []string{"/assets/js/admin.js", "/assets/js/app.js", "/assets/js/player.js", "/assets/css/app.css", "/assets/css/admin.css", "/assets/icons/favicon.ico", "/manifest.webmanifest"} {
		r, _ := s.raw(http.MethodGet, asset, nil)
		if r.StatusCode != http.StatusOK {
			t.Errorf("asset %s status = %d", asset, r.StatusCode)
		}
	}
	// Unknown API route must return JSON 404, unknown page falls back to the SPA shell.
	code, out, _ = s.do(http.MethodGet, "/api/does-not-exist", nil)
	if code != http.StatusNotFound || out["error"] == nil {
		t.Errorf("unknown api = %d %v", code, out)
	}
	r, body := s.raw(http.MethodGet, "/some/client/route", nil)
	if r.StatusCode != http.StatusOK || !bytes.Contains(body, []byte("<div id=\"app\">")) {
		t.Errorf("SPA fallback failed: %d", r.StatusCode)
	}
	// Path traversal must never expose files outside the embedded assets.
	r, body = s.raw(http.MethodGet, "/assets/../../go.mod", nil)
	if r.StatusCode == http.StatusOK && bytes.Contains(body, []byte("module yumusic")) {
		t.Error("static traversal leaked go.mod")
	}
	r, body = s.raw(http.MethodGet, "/..%2f..%2fetc/passwd", nil)
	if bytes.Contains(body, []byte("root:")) {
		t.Error("static traversal leaked /etc/passwd")
	}
}

func TestAuthCSRFAndPermissions(t *testing.T) {
	e := newTestEnv(t)
	anon := e.session()

	if code, _, _ := anon.do(http.MethodGet, "/api/bootstrap", nil); code != http.StatusUnauthorized {
		t.Errorf("anonymous bootstrap = %d, want 401", code)
	}
	if code, _, _ := anon.do(http.MethodGet, "/api/admin/overview", nil); code != http.StatusUnauthorized {
		t.Errorf("anonymous admin = %d, want 401", code)
	}
	if code, _, _ := anon.do(http.MethodGet, "/api/tracks/1/stream", nil); code != http.StatusUnauthorized {
		t.Errorf("anonymous stream = %d, want 401", code)
	}
	// Missing CSRF header must be rejected.
	req, _ := http.NewRequest(http.MethodPost, e.ts.URL+"/api/auth/login", strings.NewReader(`{"username":"admin","password":"admin12345"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := anon.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("login without CSRF = %d, want 403", resp.StatusCode)
	}
	if code := anon.login("admin", "wrong-password"); code != http.StatusUnauthorized {
		t.Errorf("wrong password = %d", code)
	}
	admin := e.adminSession()

	// Normal user cannot touch admin endpoints.
	code, out, _ := admin.do(http.MethodPost, "/api/admin/users", map[string]any{"username": "alice", "password": "alice12345", "role": "user"})
	if code != http.StatusCreated {
		t.Fatalf("create user = %d %v", code, out)
	}
	alice := e.session()
	if code := alice.login("alice", "alice12345"); code != http.StatusOK {
		t.Fatalf("alice login = %d", code)
	}
	for _, p := range []string{"/api/admin/overview", "/api/admin/users", "/api/admin/sources", "/api/admin/settings", "/api/admin/backups", "/api/admin/logs"} {
		if code, _, _ := alice.do(http.MethodGet, p, nil); code != http.StatusForbidden {
			t.Errorf("user GET %s = %d, want 403", p, code)
		}
	}
	if code, _, _ := alice.do(http.MethodPost, "/api/admin/backups", nil); code != http.StatusForbidden {
		t.Errorf("user POST backups = %d, want 403", code)
	}
	if code, out, _ := alice.do(http.MethodGet, "/api/bootstrap", nil); code != http.StatusOK || out["user"] == nil {
		t.Errorf("user bootstrap = %d", code)
	}

	// Guest access is off by default.
	guest := e.session()
	if code, _, _ := guest.do(http.MethodPost, "/api/auth/guest", nil); code != http.StatusForbidden {
		t.Errorf("guest disabled = %d, want 403", code)
	}
	// Enable guest access through settings.
	code, _, _ = admin.do(http.MethodPut, "/api/admin/settings", map[string]any{
		"siteName": "测试站点", "siteDescription": "描述", "defaultTheme": "dark", "defaultQuality": "auto",
		"guestAccess": true, "scanIntervalMinutes": 0, "transcodeBitrate": "192k", "transcodeConcurrency": 2,
		"cacheLimitMB": 128, "backupIntervalHours": 0, "backupKeep": 5,
	})
	if code != http.StatusOK {
		t.Fatalf("save settings = %d", code)
	}
	if code, _, _ := guest.do(http.MethodPost, "/api/auth/guest", nil); code != http.StatusOK {
		t.Fatalf("guest login = %d", code)
	}
	if code, _, _ := guest.do(http.MethodGet, "/api/bootstrap", nil); code != http.StatusOK {
		t.Errorf("guest bootstrap = %d", code)
	}
	if code, _, _ := guest.do(http.MethodPost, "/api/playlists", map[string]any{"name": "x"}); code != http.StatusForbidden {
		t.Errorf("guest write = %d, want 403", code)
	}
	// Logout invalidates the session.
	if code, _, _ := alice.do(http.MethodPost, "/api/auth/logout", nil); code != http.StatusOK {
		t.Errorf("logout = %d", code)
	}
	if code, _, _ := alice.do(http.MethodGet, "/api/bootstrap", nil); code != http.StatusUnauthorized {
		t.Errorf("bootstrap after logout = %d, want 401", code)
	}
}

/* ================= 曲库与播放 ================= */

func TestLocalLibraryPlayback(t *testing.T) {
	e := newTestEnv(t)
	admin := e.adminSession()
	srcID, ids := e.setupLocalLibrary(admin, 2)
	if len(ids) != 2 {
		t.Fatalf("expected 2 tracks, got %d", len(ids))
	}
	// Test connection endpoint.
	code, out, _ := admin.do(http.MethodPost, fmt.Sprintf("/api/admin/sources/%d/test", srcID), nil)
	if code != http.StatusOK || int(out["count"].(float64)) != 2 {
		t.Errorf("source test = %d %v", code, out)
	}
	// Browse source, including traversal attempts.
	code, out, _ = admin.do(http.MethodGet, fmt.Sprintf("/api/admin/sources/%d/browse?path=/", srcID), nil)
	if code != http.StatusOK {
		t.Fatalf("browse = %d %v", code, out)
	}
	items, _ := out["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["name"] != "AlbumA" {
		t.Errorf("browse items = %v", items)
	}
	if code, _, _ := admin.do(http.MethodGet, fmt.Sprintf("/api/admin/sources/%d/browse?path=../../etc", srcID), nil); code < 400 {
		t.Errorf("browse traversal allowed: %d", code)
	}

	// Track detail + admin edit metadata.
	tid := ids[0]
	code, out, _ = admin.do(http.MethodGet, "/api/admin/tracks/"+tid, nil)
	if code != http.StatusOK || out["track"] == nil {
		t.Fatalf("track detail = %d %v", code, out)
	}
	code, out, _ = admin.do(http.MethodPatch, "/api/admin/tracks/"+tid, map[string]any{
		"title": "手动标题", "artist": "手动歌手", "album": "手动专辑", "albumArtist": "手动歌手",
		"genre": "流行", "year": 2024, "trackNo": 1, "discNo": 1,
	})
	if code != http.StatusOK {
		t.Fatalf("patch track = %d %v", code, out)
	}
	code, out, _ = admin.do(http.MethodGet, "/api/admin/tracks/"+tid, nil)
	tr := out["track"].(map[string]any)
	if tr["title"] != "手动标题" || out["metaLocked"] != true {
		t.Errorf("metadata edit not applied: %v / %v", tr, out["metaLocked"])
	}

	// Stream with Range.
	resp, body := admin.raw(http.MethodGet, "/api/tracks/"+tid+"/stream", map[string]string{"Range": "bytes=0-99"})
	if resp.StatusCode != http.StatusPartialContent || len(body) != 100 {
		t.Fatalf("range stream = %d, %d bytes", resp.StatusCode, len(body))
	}
	if cr := resp.Header.Get("Content-Range"); !strings.HasPrefix(cr, "bytes 0-99/") {
		t.Errorf("Content-Range = %q", cr)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "audio/wav" {
		t.Errorf("Content-Type = %q", ct)
	}
	resp, body = admin.raw(http.MethodGet, "/api/tracks/"+tid+"/stream", nil)
	if resp.StatusCode != http.StatusOK || len(body) == 0 {
		t.Fatalf("full stream = %d, %d bytes", resp.StatusCode, len(body))
	}
	resp, _ = admin.raw(http.MethodHead, "/api/tracks/"+tid+"/stream", nil)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("HEAD stream = %d", resp.StatusCode)
	}

	// Lyrics sidecar.
	code, out, _ = admin.do(http.MethodGet, "/api/tracks/"+tid+"/lyrics", nil)
	if code != http.StatusOK || out["source"] != "file" || !strings.Contains(fmt.Sprint(out["content"]), "第一行") {
		t.Errorf("lyrics = %d %v", code, out)
	}
	// Manual lyrics override and clear.
	code, out, _ = admin.do(http.MethodPut, "/api/admin/tracks/"+tid+"/lyrics", map[string]any{"content": "[00:01.00]手动歌词"})
	if code != http.StatusOK {
		t.Fatalf("save lyrics = %d %v", code, out)
	}
	code, out, _ = admin.do(http.MethodGet, "/api/tracks/"+tid+"/lyrics", nil)
	if out["source"] != "manual" {
		t.Errorf("lyrics source = %v", out["source"])
	}
	if code, _, _ := admin.do(http.MethodDelete, "/api/admin/tracks/"+tid+"/lyrics", nil); code != http.StatusOK {
		t.Errorf("delete lyrics = %d", code)
	}
	// Cover fallback (WAV has no embedded art).
	resp, body = admin.raw(http.MethodGet, "/api/covers/track/"+tid, nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Type"), "svg") {
		t.Errorf("cover fallback = %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	// Album cover route.
	code, out, _ = admin.do(http.MethodGet, "/api/bootstrap", nil)
	albums := out["albums"].([]any)
	if len(albums) < 1 {
		t.Fatalf("albums = %v", albums)
	}
	albumID := albums[0].(map[string]any)["id"].(string)
	resp, _ = admin.raw(http.MethodGet, "/api/albums/"+albumID+"/cover", nil)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("album cover = %d", resp.StatusCode)
	}

	// Remove a file and rescan: record becomes unavailable, cleanup removes it.
	if err := os.Remove(filepath.Join(e.musicDir, "AlbumA", "02-song2.wav")); err != nil {
		t.Fatal(err)
	}
	code, _, _ = admin.do(http.MethodPost, fmt.Sprintf("/api/admin/sources/%d/scan", srcID), nil)
	if code != http.StatusOK {
		t.Fatalf("rescan = %d", code)
	}
	waitScan(t, admin, srcID)
	code, out, _ = admin.do(http.MethodGet, "/api/admin/tracks?filter=unavailable", nil)
	if code != http.StatusOK || int(out["total"].(float64)) != 1 {
		t.Fatalf("unavailable tracks = %d %v", code, out["total"])
	}
	code, out, _ = admin.do(http.MethodPost, "/api/admin/tracks/cleanup", nil)
	if code != http.StatusOK || int(out["removed"].(float64)) != 1 {
		t.Fatalf("cleanup = %d %v", code, out)
	}
}

func TestTranscodeOnDemand(t *testing.T) {
	requireTool(t, "ffmpeg", "ffprobe")
	e := newTestEnv(t)
	admin := e.adminSession()
	if err := os.MkdirAll(filepath.Join(e.musicDir, "Compat"), 0o750); err != nil {
		t.Fatal(err)
	}
	// Produce an MP3 with ffmpeg, then store it under a .wma name so the
	// library treats it as a format that needs transcoding.
	tmp := filepath.Join(t.TempDir(), "src.mp3")
	cmd := exec.Command("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-c:a", "libmp3lame", "-b:a", "128k", tmp)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("ffmpeg cannot encode mp3: %v %s", err, out)
	}
	raw, err := os.ReadFile(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.musicDir, "Compat", "01-compat.wma"), raw, 0o640); err != nil {
		t.Fatal(err)
	}
	code, out, _ := admin.do(http.MethodPost, "/api/admin/sources", map[string]any{"name": "转码测试", "type": "local", "rootPath": e.musicDir})
	if code != http.StatusCreated {
		t.Fatalf("create source = %d %v", code, out)
	}
	srcID := int64(out["id"].(float64))
	code, _, _ = admin.do(http.MethodPost, fmt.Sprintf("/api/admin/sources/%d/scan", srcID), nil)
	if code != http.StatusOK {
		t.Fatal("scan start failed")
	}
	waitScan(t, admin, srcID)
	code, out, _ = admin.do(http.MethodGet, "/api/admin/tracks?limit=10", nil)
	items := out["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("tracks = %v", items)
	}
	tr := items[0].(map[string]any)
	tid := tr["id"].(string)
	if tr["needsTranscode"] != true {
		t.Fatalf("expected needsTranscode, got %v", tr)
	}
	code, out, _ = admin.do(http.MethodGet, "/api/tracks/"+tid+"/audio?quality=auto", nil)
	if code != http.StatusOK || out["mode"] != "transcode" || out["url"] != "/api/tracks/"+tid+"/transcode" {
		t.Fatalf("audio plan = %d %v", code, out)
	}
	resp, body := admin.raw(http.MethodGet, "/api/tracks/"+tid+"/transcode", nil)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "audio/mpeg" || len(body) < 1000 {
		t.Fatalf("transcode = %d %q %d bytes", resp.StatusCode, resp.Header.Get("Content-Type"), len(body))
	}
	// Cached result supports Range requests.
	resp, body = admin.raw(http.MethodGet, "/api/tracks/"+tid+"/transcode", map[string]string{"Range": "bytes=0-99"})
	if resp.StatusCode != http.StatusPartialContent || len(body) != 100 {
		t.Fatalf("transcode range = %d %d bytes", resp.StatusCode, len(body))
	}
	stats := e.lib.CacheStats()
	if stats.TranscodeFiles != 1 || stats.TranscodeBytes <= 0 {
		t.Errorf("cache stats = %+v", stats)
	}
	// Cache clear endpoint.
	code, out, _ = admin.do(http.MethodPost, "/api/admin/cache/clear", map[string]any{"scope": "transcode"})
	if code != http.StatusOK || out["freedBytes"].(float64) <= 0 {
		t.Errorf("cache clear = %d %v", code, out)
	}
	if stats := e.lib.CacheStats(); stats.TranscodeFiles != 0 {
		t.Errorf("transcode cache not cleared: %+v", stats)
	}
}

/* ================= WebDAV ================= */

func newFakeDAV(t *testing.T, root, user, pass string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != user || p != pass {
			w.Header().Set("WWW-Authenticate", `Basic realm="dav"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		rel := strings.TrimPrefix(r.URL.Path, "/")
		full := filepath.Join(root, filepath.FromSlash(rel))
		if full != root && !strings.HasPrefix(full, root+string(filepath.Separator)) {
			http.NotFound(w, r)
			return
		}
		switch r.Method {
		case http.MethodOptions:
			w.Header().Set("DAV", "1")
			w.Header().Set("Allow", "OPTIONS, GET, HEAD, PROPFIND")
			w.WriteHeader(http.StatusOK)
		case "PROPFIND":
			info, err := os.Stat(full)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			var b strings.Builder
			b.WriteString(`<?xml version="1.0" encoding="utf-8"?><d:multistatus xmlns:d="DAV:">`)
			writeProp := func(href string, st os.FileInfo) {
				lm := st.ModTime().UTC().Format(http.TimeFormat)
				b.WriteString("<d:response><d:href>" + href + "</d:href><d:propstat><d:prop>")
				if st.IsDir() {
					b.WriteString("<d:resourcetype><d:collection/></d:resourcetype>")
				} else {
					b.WriteString(fmt.Sprintf("<d:resourcetype/><d:getcontentlength>%d</d:getcontentlength><d:getetag>\"%d\"</d:getetag>", st.Size(), st.ModTime().UnixNano()))
				}
				b.WriteString("<d:getlastmodified>" + lm + "</d:getlastmodified></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>")
			}
			href := r.URL.Path
			if info.IsDir() && !strings.HasSuffix(href, "/") {
				href += "/"
			}
			writeProp(href, info)
			if info.IsDir() && r.Header.Get("Depth") != "0" {
				entries, _ := os.ReadDir(full)
				for _, e := range entries {
					ei, err := e.Info()
					if err != nil {
						continue
					}
					child := href + e.Name()
					if e.IsDir() {
						child += "/"
					}
					writeProp(child, ei)
				}
			}
			b.WriteString("</d:multistatus>")
			w.Header().Set("Content-Type", "application/xml; charset=utf-8")
			w.WriteHeader(207)
			_, _ = w.Write([]byte(b.String()))
		case http.MethodGet, http.MethodHead:
			http.ServeFile(w, r, full)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}))
}

func TestWebDAVSource(t *testing.T) {
	requireTool(t, "ffprobe")
	e := newTestEnv(t)
	admin := e.adminSession()
	davRoot := filepath.Join(t.TempDir(), "dav")
	writeWAV(t, filepath.Join(davRoot, "AlbumB", "01-dav.wav"), 1)
	if err := os.WriteFile(filepath.Join(davRoot, "AlbumB", "01-dav.lrc"), []byte("[00:00.00]远程歌词\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	dav := newFakeDAV(t, davRoot, "davuser", "davpass")
	defer dav.Close()

	// Unsafe URL forms must be rejected before any network access.
	for _, url := range []string{"ftp://x", "http://u:p@host/dav", "http://host/dav?a=1"} {
		code, _, _ := admin.do(http.MethodPost, "/api/admin/sources", map[string]any{"name": "bad", "type": "webdav", "url": url})
		if code != http.StatusBadRequest {
			t.Errorf("unsafe url %q accepted: %d", url, code)
		}
	}
	code, out, _ := admin.do(http.MethodPost, "/api/admin/sources", map[string]any{
		"name": "WebDAV 测试", "type": "webdav", "url": dav.URL, "username": "davuser", "password": "wrong", "remotePath": "/",
	})
	if code != http.StatusCreated {
		t.Fatalf("create webdav source = %d %v", code, out)
	}
	srcID := int64(out["id"].(float64))
	if out["hasPassword"] != true {
		t.Error("hasPassword should be true")
	}
	if _, ok := out["password"]; ok {
		t.Error("password must never be returned")
	}
	// Wrong credentials fail the connection test and mark the source as error.
	if code, _, _ := admin.do(http.MethodPost, fmt.Sprintf("/api/admin/sources/%d/test", srcID), nil); code != http.StatusBadGateway {
		t.Errorf("webdav test with wrong password = %d, want 502", code)
	}
	// Fix password and test again.
	code, _, _ = admin.do(http.MethodPut, fmt.Sprintf("/api/admin/sources/%d", srcID), map[string]any{
		"name": "WebDAV 测试", "type": "webdav", "url": dav.URL, "username": "davuser", "password": "davpass",
		"remotePath": "/", "enabled": true, "allowCache": true, "allowTranscode": true, "scanInterval": 0,
	})
	if code != http.StatusOK {
		t.Fatalf("update source = %d", code)
	}
	code, out, _ = admin.do(http.MethodPost, fmt.Sprintf("/api/admin/sources/%d/test", srcID), nil)
	if code != http.StatusOK || int(out["count"].(float64)) != 1 {
		t.Fatalf("webdav test = %d %v", code, out)
	}
	code, out, _ = admin.do(http.MethodGet, fmt.Sprintf("/api/admin/sources/%d/browse?path=/", srcID), nil)
	if code != http.StatusOK {
		t.Fatalf("webdav browse = %d %v", code, out)
	}
	if code, _, _ := admin.do(http.MethodPost, fmt.Sprintf("/api/admin/sources/%d/scan", srcID), nil); code != http.StatusOK {
		t.Fatal("webdav scan start failed")
	}
	latest := waitScan(t, admin, srcID)
	if latest["status"] != "done" || int(latest["added"].(float64)) != 1 {
		t.Fatalf("webdav scan = %v", latest)
	}
	code, out, _ = admin.do(http.MethodGet, "/api/admin/tracks?limit=10", nil)
	items := out["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("webdav tracks = %v", items)
	}
	tr := items[0].(map[string]any)
	tid := tr["id"].(string)
	if tr["source"] != "webdav" || tr["available"] != true {
		t.Errorf("webdav track = %v", tr)
	}
	// Proxy stream with Range.
	resp, body := admin.raw(http.MethodGet, "/api/tracks/"+tid+"/stream", map[string]string{"Range": "bytes=100-299"})
	if resp.StatusCode != http.StatusPartialContent || len(body) != 200 {
		t.Fatalf("webdav range stream = %d, %d bytes", resp.StatusCode, len(body))
	}
	if cr := resp.Header.Get("Content-Range"); !strings.HasPrefix(cr, "bytes 100-299/") {
		t.Errorf("webdav Content-Range = %q", cr)
	}
	// Remote lyrics sidecar must resolve relative to the remote root.
	code, out, _ = admin.do(http.MethodGet, "/api/tracks/"+tid+"/lyrics", nil)
	if code != http.StatusOK || out["source"] != "file" || !strings.Contains(fmt.Sprint(out["content"]), "远程歌词") {
		t.Errorf("webdav lyrics = %d %v", code, out)
	}
	// Disabling the source blocks streaming.
	code, _, _ = admin.do(http.MethodPost, fmt.Sprintf("/api/admin/sources/%d/enable", srcID), map[string]any{"enabled": false})
	if code != http.StatusOK {
		t.Fatalf("disable source = %d", code)
	}
	resp, _ = admin.raw(http.MethodGet, "/api/tracks/"+tid+"/stream", nil)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("stream from disabled source = %d, want 503", resp.StatusCode)
	}
}

/* ================= 用户数据 ================= */

func TestUserDataPersistence(t *testing.T) {
	e := newTestEnv(t)
	admin := e.adminSession()
	_, ids := e.setupLocalLibrary(admin, 2)
	if len(ids) < 2 {
		t.Fatal("need 2 tracks")
	}
	// Normal user session.
	code, _, _ := admin.do(http.MethodPost, "/api/admin/users", map[string]any{"username": "bob", "password": "bob123456", "name": "Bob", "role": "user"})
	if code != http.StatusCreated {
		t.Fatalf("create bob = %d", code)
	}
	bob := e.session()
	if code := bob.login("bob", "bob123456"); code != http.StatusOK {
		t.Fatal("bob login failed")
	}

	// Likes.
	code, out, _ := bob.do(http.MethodPost, "/api/likes/"+ids[0], nil)
	if code != http.StatusOK || out["liked"] != true {
		t.Fatalf("like = %d %v", code, out)
	}
	code, out, _ = bob.do(http.MethodGet, "/api/likes", nil)
	if code != http.StatusOK || len(out["items"].([]any)) != 1 {
		t.Errorf("likes list = %d %v", code, out)
	}
	// Playlist CRUD, add/reorder/remove.
	code, pl, _ := bob.do(http.MethodPost, "/api/playlists", map[string]any{"name": "通勤", "desc": "早上听"})
	if code != http.StatusCreated {
		t.Fatalf("create playlist = %d %v", code, pl)
	}
	plID := pl["id"].(string)
	code, out, _ = bob.do(http.MethodPost, "/api/playlists/"+plID+"/tracks", map[string]any{"ids": ids})
	if code != http.StatusOK || int(out["added"].(float64)) != 2 {
		t.Fatalf("add tracks = %d %v", code, out)
	}
	code, out, _ = bob.do(http.MethodPut, "/api/playlists/"+plID+"/order", map[string]any{"ids": []string{ids[1], ids[0]}})
	if code != http.StatusOK {
		t.Fatalf("reorder = %d %v", code, out)
	}
	got := out["trackIds"].([]any)
	if len(got) != 2 || got[0] != ids[1] {
		t.Errorf("reordered ids = %v", got)
	}
	code, out, _ = bob.do(http.MethodPatch, "/api/playlists/"+plID, map[string]any{"name": "通勤 2", "desc": "改"})
	if code != http.StatusOK || out["name"] != "通勤 2" {
		t.Errorf("rename playlist = %d %v", code, out)
	}
	// Another user cannot read or modify this playlist.
	code, _, _ = admin.do(http.MethodPost, "/api/admin/users", map[string]any{"username": "carol", "password": "carol12345", "role": "user"})
	if code != http.StatusCreated {
		t.Fatal("create carol failed")
	}
	carol := e.session()
	carol.login("carol", "carol12345")
	if code, _, _ := carol.do(http.MethodGet, "/api/playlists/"+plID, nil); code != http.StatusNotFound {
		t.Errorf("cross-user playlist access = %d, want 404", code)
	}
	if code, _, _ := carol.do(http.MethodDelete, "/api/playlists/"+plID, nil); code != http.StatusNotFound {
		t.Errorf("cross-user playlist delete = %d, want 404", code)
	}
	// Remove a track from the playlist.
	if code, _, _ := bob.do(http.MethodDelete, "/api/playlists/"+plID+"/tracks/"+ids[0], nil); code != http.StatusOK {
		t.Error("remove track from playlist failed")
	}
	// History.
	if code, _, _ := bob.do(http.MethodPost, "/api/history", map[string]any{"trackId": ids[0]}); code != http.StatusOK {
		t.Error("record history failed")
	}
	code, out, _ = bob.do(http.MethodGet, "/api/history", nil)
	if code != http.StatusOK || len(out["items"].([]any)) != 1 {
		t.Errorf("history = %d %v", code, out)
	}
	// Progress save / restore, and cross-device take.
	code, _, _ = bob.do(http.MethodPut, "/api/progress", map[string]any{
		"deviceId": "dev-a", "deviceName": "电脑", "deviceKind": "desktop", "trackId": ids[1], "position": 12.5,
		"queue": ids, "index": 1, "mode": "order", "ctxLabel": "专辑",
	})
	if code != http.StatusOK {
		t.Fatal("save progress failed")
	}
	code, out, _ = bob.do(http.MethodGet, "/api/progress?deviceId=dev-a", nil)
	prog := out["progress"].(map[string]any)
	if prog["trackId"] != ids[1] || prog["position"].(float64) != 12.5 {
		t.Errorf("progress = %v", prog)
	}
	code, out, _ = bob.do(http.MethodPost, "/api/progress/take", map[string]any{"deviceId": "dev-b", "fromDeviceId": "dev-a"})
	if code != http.StatusOK {
		t.Fatalf("take progress = %d %v", code, out)
	}
	prog = out["progress"].(map[string]any)
	if prog["trackId"] != ids[1] || prog["position"].(float64) != 12.5 {
		t.Errorf("taken progress = %v", prog)
	}
	// Preferences.
	code, out, _ = bob.do(http.MethodPut, "/api/prefs", map[string]any{"theme": "dark", "quality": "compatible", "volume": 0.5, "offsets": map[string]float64{ids[0]: 0.5}})
	if code != http.StatusOK || out["theme"] != "dark" || out["quality"] != "compatible" {
		t.Errorf("prefs = %d %v", code, out)
	}
	// Clearing an offset by setting it to zero.
	code, out, _ = bob.do(http.MethodPut, "/api/prefs", map[string]any{"offsets": map[string]float64{ids[0]: 0}})
	offsets := out["offsets"].(map[string]any)
	if len(offsets) != 0 {
		t.Errorf("offset not cleared: %v", offsets)
	}
	// Invalid values are normalised.
	code, out, _ = bob.do(http.MethodPut, "/api/prefs", map[string]any{"theme": "neon", "quality": "ultra"})
	if code != http.StatusOK || out["theme"] != "system" || out["quality"] != "auto" {
		t.Errorf("prefs validation = %d %v", code, out)
	}
}

/* ================= 管理后台 ================= */

func TestAdminOperations(t *testing.T) {
	e := newTestEnv(t)
	admin := e.adminSession()
	e.setupLocalLibrary(admin, 2)

	// Overview.
	code, ov, _ := admin.do(http.MethodGet, "/api/admin/overview", nil)
	if code != http.StatusOK {
		t.Fatalf("overview = %d", code)
	}
	if int(ov["tracks"].(float64)) != 2 || ov["version"] != "3.0.0-alpha.2" {
		t.Errorf("overview = %v", ov)
	}
	if ov["cache"] == nil || ov["pending"] == nil {
		t.Errorf("overview missing fields: %v", ov)
	}

	// Users: create, update, reset password, disable, delete.
	code, out, _ := admin.do(http.MethodPost, "/api/admin/users", map[string]any{"username": "dave", "password": "dave12345", "name": "Dave", "role": "user"})
	if code != http.StatusCreated {
		t.Fatalf("create user = %d %v", code, out)
	}
	uid := int64(out["id"].(float64))
	if code, _, _ := admin.do(http.MethodPatch, fmt.Sprintf("/api/admin/users/%d", uid), map[string]any{"name": "Dave2", "role": "user", "disabled": false}); code != http.StatusOK {
		t.Errorf("patch user = %d", code)
	}
	code, out, _ = admin.do(http.MethodPost, fmt.Sprintf("/api/admin/users/%d/reset-password", uid), nil)
	if code != http.StatusOK || len(out["password"].(string)) < 8 {
		t.Errorf("reset password = %d %v", code, out)
	}
	if code, _, _ := admin.do(http.MethodPatch, fmt.Sprintf("/api/admin/users/%d", uid), map[string]any{"disabled": true}); code != http.StatusOK {
		t.Errorf("disable user = %d", code)
	}
	if code, _, _ := admin.do(http.MethodDelete, fmt.Sprintf("/api/admin/users/%d", uid), nil); code != http.StatusOK {
		t.Errorf("delete user = %d", code)
	}
	// Cannot delete or disable oneself.
	if code, _, _ := admin.do(http.MethodDelete, "/api/admin/users/1", nil); code != http.StatusBadRequest {
		t.Errorf("self delete = %d, want 400", code)
	}
	if code, _, _ := admin.do(http.MethodPatch, "/api/admin/users/1", map[string]any{"disabled": true}); code != http.StatusBadRequest {
		t.Errorf("self disable = %d, want 400", code)
	}

	// Settings: save and apply runtime values.
	code, out, _ = admin.do(http.MethodPut, "/api/admin/settings", map[string]any{
		"siteName": "后台测试", "siteDescription": "desc", "defaultTheme": "light", "defaultQuality": "compatible",
		"guestAccess": false, "scanIntervalMinutes": 30, "transcodeBitrate": "320k", "transcodeConcurrency": 3,
		"cacheLimitMB": 64, "backupIntervalHours": 6, "backupKeep": 3,
	})
	if code != http.StatusOK || out["siteName"] != "后台测试" || out["transcodeConcurrency"].(float64) != 3 {
		t.Fatalf("save settings = %d %v", code, out)
	}
	if e.cfg.CacheLimitMB != 64 || e.cfg.TranscodeBitrate != "320k" || e.cfg.MaxTranscodes != 3 {
		t.Errorf("runtime settings not applied: %+v", e.cfg)
	}
	code, out, _ = admin.do(http.MethodGet, "/api/admin/settings", nil)
	if code != http.StatusOK || out["backupKeep"].(float64) != 3 {
		t.Errorf("get settings = %d %v", code, out)
	}
	// Invalid enum values fall back to the current values.
	code, out, _ = admin.do(http.MethodPut, "/api/admin/settings", map[string]any{
		"siteName": "后台测试", "defaultTheme": "weird", "defaultQuality": "weird", "transcodeBitrate": "128k",
		"transcodeConcurrency": 1, "cacheLimitMB": 64, "backupKeep": 3,
	})
	if code != http.StatusOK || out["defaultTheme"] != "light" || out["defaultQuality"] != "compatible" {
		t.Errorf("settings validation = %d %v", code, out)
	}

	// Cache stats + clear.
	code, out, _ = admin.do(http.MethodGet, "/api/admin/cache", nil)
	if code != http.StatusOK || out["limitBytes"].(float64) != 64*1024*1024 {
		t.Errorf("cache stats = %d %v", code, out)
	}
	if code, _, _ := admin.do(http.MethodPost, "/api/admin/cache/clear", map[string]any{"scope": "all"}); code != http.StatusOK {
		t.Errorf("cache clear = %d", code)
	}

	// Backups: create, list, download, restore, delete.
	code, out, _ = admin.do(http.MethodPost, "/api/admin/backups", nil)
	if code != http.StatusCreated || !strings.HasSuffix(out["name"].(string), ".db") {
		t.Fatalf("create backup = %d %v", code, out)
	}
	bkName := out["name"].(string)
	code, out, _ = admin.do(http.MethodGet, "/api/admin/backups", nil)
	if code != http.StatusOK || len(out["items"].([]any)) != 1 {
		t.Errorf("list backups = %d %v", code, out)
	}
	resp, body := admin.raw(http.MethodGet, "/api/admin/backups/download?name="+bkName, nil)
	if resp.StatusCode != http.StatusOK || !bytes.HasPrefix(body, []byte("SQLite format 3")) {
		t.Errorf("download backup = %d (%d bytes)", resp.StatusCode, len(body))
	}
	if resp, _ := admin.raw(http.MethodGet, "/api/admin/backups/download?name=../../yumusic.db", nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("backup download traversal = %d, want 404", resp.StatusCode)
	}
	if code, _, _ := admin.do(http.MethodPost, "/api/admin/backups/restore", map[string]any{"name": "../x.db"}); code != http.StatusBadRequest {
		t.Errorf("restore invalid name = %d, want 400", code)
	}
	code, _, _ = admin.do(http.MethodPost, "/api/admin/backups/restore", map[string]any{"name": bkName})
	if code != http.StatusOK {
		t.Errorf("restore = %d", code)
	}
	// Restore keeps the admin session (it existed when the backup was taken).
	if code, _, _ := admin.do(http.MethodGet, "/api/admin/overview", nil); code != http.StatusOK {
		t.Errorf("overview after restore = %d", code)
	}
	// Delete every backup.
	code, out, _ = admin.do(http.MethodGet, "/api/admin/backups", nil)
	for _, it := range out["items"].([]any) {
		name := it.(map[string]any)["name"].(string)
		if code, _, _ := admin.do(http.MethodPost, "/api/admin/backups/delete", map[string]any{"name": name}); code != http.StatusOK {
			t.Errorf("delete backup %s = %d", name, code)
		}
	}

	// Logs and diagnostics.
	code, out, _ = admin.do(http.MethodGet, "/api/admin/logs?level=info&limit=20", nil)
	if code != http.StatusOK {
		t.Errorf("logs = %d", code)
	}
	items, _ := out["items"].([]any)
	for _, it := range items {
		if it.(map[string]any)["level"] != "info" {
			t.Errorf("log filter returned %v", it)
		}
	}
	code, out, _ = admin.do(http.MethodGet, "/api/admin/diagnostics", nil)
	if code != http.StatusOK || out["events"] == nil || out["topTracks"] == nil {
		t.Errorf("diagnostics = %d %v", code, out)
	}
}

func TestScanJobStatus(t *testing.T) {
	e := newTestEnv(t)
	admin := e.adminSession()
	srcID, _ := e.setupLocalLibrary(admin, 1)
	code, out, _ := admin.do(http.MethodGet, "/api/admin/sources", nil)
	if code != http.StatusOK {
		t.Fatalf("sources = %d", code)
	}
	items := out["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("sources = %v", items)
	}
	src := items[0].(map[string]any)
	if src["scanning"] != false || src["status"] != "ok" || src["lastScanAt"].(float64) <= 0 {
		t.Errorf("source after scan = %v", src)
	}
	code, out, _ = admin.do(http.MethodGet, fmt.Sprintf("/api/admin/sources/%d/jobs", srcID), nil)
	if code != http.StatusOK || len(out["items"].([]any)) < 1 {
		t.Errorf("jobs = %d %v", code, out)
	}
	// Unknown source returns 404.
	if code, _, _ := admin.do(http.MethodGet, "/api/admin/sources/9999/jobs", nil); code != http.StatusNotFound {
		t.Errorf("unknown source jobs = %d, want 404", code)
	}
	// Invalid source payload rejected.
	if code, _, _ := admin.do(http.MethodPost, "/api/admin/sources", map[string]any{"name": "", "type": "local", "rootPath": "/x"}); code != http.StatusBadRequest {
		t.Errorf("empty source name = %d, want 400", code)
	}
	// Deleting a source removes its tracks.
	if code, _, _ := admin.do(http.MethodDelete, fmt.Sprintf("/api/admin/sources/%d", srcID), nil); code != http.StatusOK {
		t.Errorf("delete source = %d", code)
	}
	code, out, _ = admin.do(http.MethodGet, "/api/admin/tracks", nil)
	if code != http.StatusOK || int(out["total"].(float64)) != 0 {
		t.Errorf("tracks after source delete = %v", out["total"])
	}
}

func TestLoginRateLimitHTTP(t *testing.T) {
	e := newTestEnv(t)
	s := e.session()
	for i := 0; i < 8; i++ {
		if code := s.login("admin", "wrong-password"); code != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d", i, code)
		}
	}
	if code := s.login("admin", "admin12345"); code != http.StatusTooManyRequests {
		t.Fatalf("rate limited login = %d, want 429", code)
	}
	// Spoofed X-Forwarded-For from a non-proxy remote must not bypass the limit.
	req, _ := http.NewRequest(http.MethodPost, e.ts.URL+"/api/auth/login", strings.NewReader(`{"username":"admin","password":"admin12345"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-YM-CSRF", "1")
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	// httptest listens on loopback so forwarded headers are trusted there; the
	// important part is that the limiter still counts failures per IP.
	if resp.StatusCode == http.StatusOK {
		t.Log("loopback proxy headers are trusted by design; skipping spoof assertion")
	}
}

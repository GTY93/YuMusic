package api

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"yumusic/internal/auth"
	"yumusic/internal/backup"
	"yumusic/internal/config"
	"yumusic/internal/library"
	"yumusic/internal/logx"
	"yumusic/internal/settings"
	"yumusic/internal/version"
)

// Server wires all HTTP handlers together.
type Server struct {
	db       *sql.DB
	cfg      *config.Config
	auth     *auth.Service
	lib      *library.Service
	settings *settings.Service
	logs     *logx.Store
	backups  *backup.Manager
	web      fs.FS
	started  time.Time
	version  string

	playbackMu      sync.Mutex
	playbackReports []playbackReport
}

// New creates an API server.
func New(db *sql.DB, cfg *config.Config, a *auth.Service, lib *library.Service, st *settings.Service, lg *logx.Store, bm *backup.Manager, webFS fs.FS) *Server {
	return &Server{db: db, cfg: cfg, auth: a, lib: lib, settings: st, logs: lg, backups: bm, web: webFS, started: time.Now(), version: version.Version}
}

func runtimeVersion() string { return runtime.Version() }

type reqCtx struct {
	w      http.ResponseWriter
	r      *http.Request
	user   *auth.User
	token  string
	device string
	status int
}

type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Handler returns the root handler with security headers, recovery and access
// logging applied.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: 200}
		defer func() {
			if v := recover(); v != nil {
				slog.Error("panic in handler", "path", r.URL.Path, "panic", fmt.Sprint(v))
				if !rec.wrote {
					writeError(rec, http.StatusInternalServerError, "internal_error", "服务器内部错误")
				}
			}
			slog.Debug("http", "method", r.Method, "path", r.URL.Path, "status", rec.status, "ms", time.Since(start).Milliseconds())
		}()
		h := rec
		setSecurityHeaders(h)
		s.route(h, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.wrote {
		return
	}
	s.status = code
	s.wrote = true
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if !s.wrote {
		s.wrote = true
	}
	return s.ResponseWriter.Write(b)
}

func (s *statusRecorder) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func setSecurityHeaders(w http.ResponseWriter) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data: blob:; media-src 'self' blob:; style-src 'self' 'unsafe-inline'; script-src 'self' 'unsafe-inline'; connect-src 'self'; font-src 'self'; frame-ancestors 'none'; base-uri 'self'")
}

/* ---------- helpers ---------- */

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if v == nil {
		return
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"error": apiError{Code: code, Message: message}})
}

func (c *reqCtx) ok(v any) { writeJSON(c.w, http.StatusOK, v) }

func (c *reqCtx) fail(status int, code, message string) {
	writeError(c.w, status, code, message)
}

// decodeJSON reads a JSON body with a size cap.
func decodeJSON(r *http.Request, dst any) error {
	body := io.LimitReader(r.Body, 1<<20)
	dec := json.NewDecoder(body)
	if err := dec.Decode(dst); err != nil {
		return errors.New("请求内容格式不正确")
	}
	return nil
}

func parseInt64(s string) (int64, bool) {
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil && n > 0
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	// Forwarded headers are only honoured when the request comes from a local
	// reverse proxy; otherwise any client could spoof its address and bypass
	// the login rate limit.
	if isTrustedProxy(host) {
		if fwd := r.Header.Get("X-Forwarded-For"); fwd != "" {
			parts := strings.Split(fwd, ",")
			if ip := strings.TrimSpace(parts[0]); ip != "" {
				return ip
			}
		}
	}
	return host
}

func isTrustedProxy(host string) bool {
	ip := net.ParseIP(strings.TrimSpace(host))
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate()
}

func isHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	return isTrustedProxy(host) && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func newID(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b)
}

/* ---------- routing ---------- */

func (s *Server) route(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.URL.Path, "/api/") {
		s.serveStatic(w, r)
		return
	}
	c := &reqCtx{w: w, r: r}
	if tok, err := r.Cookie("ym_session"); err == nil && tok.Value != "" {
		if u, ok := s.auth.UserBySession(tok.Value); ok {
			c.user = &u
			c.token = tok.Value
		}
	}
	c.device = r.Header.Get("X-YM-Device")
	if len(c.device) > 64 {
		c.device = c.device[:64]
	}
	// CSRF protection: state changing requests must carry the custom header.
	if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
		if r.Header.Get("X-YM-CSRF") != "1" {
			c.fail(http.StatusForbidden, "csrf", "请求缺少必要的校验头")
			return
		}
	}
	segs := splitPath(strings.TrimPrefix(r.URL.Path, "/api/"))
	if len(segs) == 0 {
		c.fail(http.StatusNotFound, "not_found", "接口不存在")
		return
	}
	switch segs[0] {
	case "health":
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "version": s.version})
	case "auth":
		s.routeAuth(c, segs[1:])
	case "public":
		s.routePublic(c, segs[1:])
	case "bootstrap":
		s.requireUser(c, func() { s.handleBootstrap(c) })
	case "tracks":
		s.routeTracks(c, segs[1:])
	case "playback":
		s.requireUser(c, func() { s.routePlayback(c, segs[1:]) })
	case "albums":
		s.routeAlbums(c, segs[1:])
	case "artists":
		s.routeArtists(c, segs[1:])
	case "search":
		s.requireUser(c, func() { s.handleSearch(c) })
	case "likes":
		s.requireUser(c, func() { s.routeLikes(c, segs[1:]) })
	case "playlists":
		s.requireUser(c, func() { s.routePlaylists(c, segs[1:]) })
	case "history":
		s.requireUser(c, func() { s.routeHistory(c, segs[1:]) })
	case "progress":
		s.requireUser(c, func() { s.routeProgress(c, segs[1:]) })
	case "prefs":
		s.requireUser(c, func() { s.routePrefs(c, segs[1:]) })
	case "covers":
		s.requireUser(c, func() { s.routeCovers(c, segs[1:]) })
	case "admin":
		s.requireAdmin(c, func() { s.routeAdmin(c, segs[1:]) })
	default:
		c.fail(http.StatusNotFound, "not_found", "接口不存在")
	}
}

func splitPath(p string) []string {
	raw := strings.Split(strings.Trim(p, "/"), "/")
	out := make([]string, 0, len(raw))
	for _, s := range raw {
		if s == "" {
			continue
		}
		if dec, err := unescape(s); err == nil {
			out = append(out, dec)
		} else {
			out = append(out, s)
		}
	}
	return out
}

func (s *Server) requireUser(c *reqCtx, next func()) {
	if c.user == nil {
		c.fail(http.StatusUnauthorized, "unauthorized", "请先登录")
		return
	}
	next()
}

// requireWrite blocks read-only guest sessions from mutating data.
func (c *reqCtx) requireWrite() bool {
	if c.user != nil && c.user.Role == "guest" {
		c.fail(http.StatusForbidden, "guest_readonly", "访客模式仅可浏览与播放")
		return false
	}
	return true
}

func (s *Server) requireAdmin(c *reqCtx, next func()) {
	if c.user == nil {
		c.fail(http.StatusUnauthorized, "unauthorized", "请先登录")
		return
	}
	if c.user.Role != "admin" {
		c.fail(http.StatusForbidden, "forbidden", "需要管理员权限")
		return
	}
	next()
}

/* ---------- static files ---------- */

func (s *Server) serveStatic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	p := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if p == "" {
		p = "index.html"
	}
	if strings.HasPrefix(p, "api/") {
		http.NotFound(w, r)
		return
	}
	f, err := s.web.Open(p)
	if err != nil {
		// Unknown path: let the client side router handle it.
		if p != "index.html" && !strings.Contains(path.Base(p), ".") {
			p = "index.html"
			f, err = s.web.Open(p)
		}
		if err != nil {
			http.NotFound(w, r)
			return
		}
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	if rs, ok := f.(io.ReadSeeker); ok {
		switch {
		case strings.HasPrefix(p, "assets/"):
			w.Header().Set("Cache-Control", "public, max-age=3600")
		default:
			w.Header().Set("Cache-Control", "no-cache")
		}
		http.ServeContent(w, r, path.Base(p), info.ModTime(), rs)
		return
	}
	http.ServeFile(w, r, p)
}

// contextWithUser is a helper for tests.
func contextWithUser(ctx context.Context, u auth.User) context.Context {
	return context.WithValue(ctx, userKey{}, u)
}

type userKey struct{}

var _ = os.Getenv

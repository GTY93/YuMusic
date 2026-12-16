package library

import (
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"fmt"
	"html"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const defaultCoverSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 600 600"><defs><linearGradient id="g" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="#1d3a3a"/><stop offset=".55" stop-color="#16262c"/><stop offset="1" stop-color="#101214"/></linearGradient><linearGradient id="a" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="#5DE1C3"/><stop offset="1" stop-color="#2b9c86"/></linearGradient></defs><rect width="600" height="600" fill="url(#g)"/><circle cx="300" cy="300" r="190" fill="none" stroke="#ffffff" stroke-opacity=".08" stroke-width="2"/><circle cx="300" cy="300" r="132" fill="none" stroke="#ffffff" stroke-opacity=".06" stroke-width="2"/><g fill="url(#a)"><path d="M256 392V214l116-26v172a30 30 0 1 1-16-26V240l-84 19v143a30 30 0 1 1-16-26z"/></g></svg>`

// coverFilePath returns the absolute path of a stored cover image.
func (s *Service) coverFilePath(name string) string {
	return filepath.Join(s.cfg.DataDir, "covers", name)
}

// TrackCoverFile resolves (and lazily extracts for WebDAV) the cover file name
// of a track, falling back to its album cover. Positive and negative lookups
// are cached, and concurrent requests for the same track are serialised so
// FFmpeg is not launched repeatedly.
func (s *Service) TrackCoverFile(track TrackRow) string {
	if name, ok := s.cachedCover(track.ID); ok {
		return name
	}
	lockAny, _ := s.coverLocks.LoadOrStore(track.ID, &sync.Mutex{})
	lock := lockAny.(*sync.Mutex)
	lock.Lock()
	defer lock.Unlock()
	if name, ok := s.cachedCover(track.ID); ok {
		return name
	}
	name := s.resolveTrackCover(track)
	s.coverMu.Lock()
	if s.coverCache == nil {
		s.coverCache = map[int64]coverCacheEntry{}
	}
	s.coverCache[track.ID] = coverCacheEntry{name: name, at: time.Now()}
	s.coverMu.Unlock()
	return name
}

func (s *Service) cachedCover(trackID int64) (string, bool) {
	s.coverMu.Lock()
	defer s.coverMu.Unlock()
	c, ok := s.coverCache[trackID]
	if !ok {
		return "", false
	}
	ttl := 10 * time.Minute
	if c.name == "" {
		ttl = 2 * time.Minute
	}
	if time.Since(c.at) > ttl {
		delete(s.coverCache, trackID)
		return "", false
	}
	return c.name, true
}

func (s *Service) resolveTrackCover(track TrackRow) string {
	if track.CoverFile != "" {
		if _, err := os.Stat(s.coverFilePath(track.CoverFile)); err == nil {
			return track.CoverFile
		}
	}
	if track.AlbumID != 0 {
		var cf string
		if err := s.db.QueryRow(`SELECT cover_file FROM albums WHERE id = ?`, track.AlbumID).Scan(&cf); err == nil && cf != "" {
			if _, err := os.Stat(s.coverFilePath(cf)); err == nil {
				return cf
			}
		}
	}
	// Lazy extraction for remote sources that were scanned without covers.
	src, pw, err := s.sourceWithPassword(track.SourceID)
	if err == nil && src.Type == "webdav" && track.CoverFile == "" {
		input := joinURL(src.URL, src.RemotePath, track.Path)
		name := coverName(track.SourceID, track.Path)
		out := s.coverFilePath(name)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if ExtractCover(ctx, input, out, basicHeaders(src.Username, pw)) == nil {
			_, _ = s.db.Exec(`UPDATE tracks SET cover_file = ? WHERE id = ?`, name, track.ID)
			_, _ = s.db.Exec(`UPDATE albums SET cover_file = ? WHERE id = ? AND (cover_file = '' OR cover_file IS NULL)`, name, track.AlbumID)
			return name
		}
	}
	return ""
}

// ServeCover writes a cover image for an album or track. kind is "album" or
// "track". Missing covers return the built-in default artwork.
func (s *Service) ServeCover(w http.ResponseWriter, r *http.Request, kind string, id int64) {
	name := ""
	switch kind {
	case "album":
		var cf sql.NullString
		if err := s.db.QueryRow(`SELECT cover_file FROM albums WHERE id = ?`, id).Scan(&cf); err == nil {
			name = cf.String
		}
	case "track":
		if t, err := s.GetTrack(id); err == nil {
			name = s.TrackCoverFile(t)
		}
	}
	if name != "" {
		if b, err := os.ReadFile(s.coverFilePath(name)); err == nil {
			w.Header().Set("Content-Type", http.DetectContentType(b))
			w.Header().Set("Cache-Control", "public, max-age=86400")
			w.Header().Set("ETag", `"`+name+`"`)
			if r.Header.Get("If-None-Match") == `"`+name+`"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			_, _ = w.Write(b)
			return
		}
	}
	w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write([]byte(defaultCoverSVG))
}

// ServeAvatar renders a deterministic gradient avatar with the artist's
// initial as an SVG.
func (s *Service) ServeAvatar(w http.ResponseWriter, r *http.Request, id int64) {
	var name string
	if err := s.db.QueryRow(`SELECT name FROM artists WHERE id = ?`, id).Scan(&name); err != nil {
		http.NotFound(w, r)
		return
	}
	initial := "?"
	if rs := []rune(strings.TrimSpace(name)); len(rs) > 0 {
		initial = string(rs[0])
	}
	h := sha1.Sum([]byte(name))
	hexs := hex.EncodeToString(h[:])
	c1 := "#" + hexs[0:6]
	c2 := "#" + hexs[6:12]
	svg := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 200 200"><defs><linearGradient id="g" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="%s"/><stop offset="1" stop-color="%s"/></linearGradient></defs><rect width="200" height="200" rx="100" fill="url(#g)"/><text x="100" y="100" dy=".35em" text-anchor="middle" font-family="system-ui,-apple-system,'PingFang SC','Microsoft YaHei',sans-serif" font-size="92" font-weight="600" fill="rgba(255,255,255,.92)">%s</text></svg>`, c1, c2, html.EscapeString(initial))
	w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write([]byte(svg))
}

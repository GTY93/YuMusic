package library

import (
	"errors"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/studio-b12/gowebdav"
)

// Lyrics is the resolved lyric document for a track.
type Lyrics struct {
	Content string `json:"content"`
	Source  string `json:"source"` // manual | file | embedded | none
}

// Lyrics resolves lyrics by priority: manual edit, sidecar .lrc next to the
// audio file, then embedded tags. Results are cached in memory so switching
// tracks does not repeat WebDAV PROPFIND/GET requests for the same song.
func (s *Service) Lyrics(track TrackRow) Lyrics {
	var content string
	err := s.db.QueryRow(`SELECT content FROM track_lyrics WHERE track_id = ?`, track.ID).Scan(&content)
	if err == nil && strings.TrimSpace(content) != "" {
		return Lyrics{Content: content, Source: "manual"}
	}
	s.lyricsMu.Lock()
	if c, ok := s.lyricsCache[track.ID]; ok {
		ttl := 10 * time.Minute
		if c.lyr.Source == "none" {
			ttl = 3 * time.Minute
		}
		if time.Since(c.at) < ttl {
			s.lyricsMu.Unlock()
			return c.lyr
		}
	}
	s.lyricsMu.Unlock()
	res := Lyrics{Source: "none"}
	if lrc := s.sidecarLyrics(track); strings.TrimSpace(lrc) != "" {
		res = Lyrics{Content: lrc, Source: "file"}
	} else if strings.TrimSpace(track.LyricsEmbed) != "" {
		res = Lyrics{Content: track.LyricsEmbed, Source: "embedded"}
	}
	s.lyricsMu.Lock()
	if s.lyricsCache == nil {
		s.lyricsCache = map[int64]lyricsCacheEntry{}
	}
	s.lyricsCache[track.ID] = lyricsCacheEntry{lyr: res, at: time.Now()}
	s.lyricsMu.Unlock()
	return res
}

func (s *Service) sidecarLyrics(track TrackRow) string {
	src, err := s.GetSource(track.SourceID)
	if err != nil {
		return ""
	}
	base := strings.TrimSuffix(track.Path, filepath.Ext(track.Path))
	lrcRel := base + ".lrc"
	if src.Type == "local" {
		candidates := []string{}
		for _, rel := range []string{lrcRel, base + ".LRC"} {
			if p, err := safeJoin(src.RootPath, rel); err == nil {
				candidates = append(candidates, p)
			}
		}
		// Case-insensitive scan of the same directory.
		if dir, err := safeJoin(src.RootPath, path.Dir(track.Path)); err == nil {
			if entries, err := os.ReadDir(dir); err == nil {
				want := strings.ToLower(path.Base(base)) + ".lrc"
				for _, e := range entries {
					if !e.IsDir() && strings.ToLower(e.Name()) == want {
						candidates = append(candidates, filepath.Join(dir, e.Name()))
					}
				}
			}
		}
		for _, p := range candidates {
			if b, err := os.ReadFile(p); err == nil && len(b) > 0 {
				return string(b)
			}
		}
		return ""
	}
	_, pw, err := s.sourceWithPassword(track.SourceID)
	if err != nil {
		return ""
	}
	client := s.davClientFor(src, pw)
	remoteRoot := src.RemotePath
	if remoteRoot == "" {
		remoteRoot = "/"
	}
	remoteDir := path.Dir(path.Join("/" + strings.TrimPrefix(track.Path, "/")))
	// One direct GET for the usual lowercase .lrc, then a single PROPFIND to
	// match other casings. This avoids repeated failed requests on every load.
	p := path.Join("/"+strings.TrimPrefix(remoteRoot, "/"), lrcRel)
	if b, err := client.Read(p); err == nil && len(b) > 0 {
		return string(b)
	}
	dir := path.Join("/"+strings.TrimPrefix(remoteRoot, "/"), strings.TrimPrefix(remoteDir, "/"))
	names := s.davDirNames(src.ID, client, dir)
	want := strings.ToLower(path.Base(base)) + ".lrc"
	for _, name := range names {
		if strings.ToLower(name) == want {
			p := path.Join(dir, name)
			if b, err := client.Read(p); err == nil && len(b) > 0 {
				return string(b)
			}
		}
	}
	return ""
}

// davDirNames lists a remote directory once and caches the file names, so
// checking sidecar lyrics for every song in the same folder does not issue a
// fresh PROPFIND each time.
func (s *Service) davDirNames(sourceID int64, client *gowebdav.Client, dir string) []string {
	key := strconv.FormatInt(sourceID, 10) + "\x00" + dir
	s.dirMu.Lock()
	if c, ok := s.dirCache[key]; ok && time.Since(c.at) < 10*time.Minute {
		s.dirMu.Unlock()
		return c.names
	}
	s.dirMu.Unlock()
	entries, err := client.ReadDir(dir)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	s.dirMu.Lock()
	if s.dirCache == nil {
		s.dirCache = map[string]dirCacheEntry{}
	}
	s.dirCache[key] = dirCacheEntry{names: names, at: time.Now()}
	s.dirMu.Unlock()
	return names
}

// SaveManualLyrics stores an edited lyric document for a track.
func (s *Service) SaveManualLyrics(trackID, userID int64, content string) error {
	if strings.TrimSpace(content) == "" {
		_, err := s.db.Exec(`DELETE FROM track_lyrics WHERE track_id = ?`, trackID)
		s.invalidateLyrics(trackID)
		return err
	}
	if len(content) > 200*1024 {
		return errors.New("歌词内容过长（上限 200 KB）")
	}
	_, err := s.db.Exec(`INSERT INTO track_lyrics(track_id, content, updated_by, updated_at) VALUES(?,?,?,?)
		ON CONFLICT(track_id) DO UPDATE SET content = excluded.content, updated_by = excluded.updated_by, updated_at = excluded.updated_at`, trackID, content, userID, nowMs())
	if err == nil {
		s.invalidateLyrics(trackID)
	}
	return err
}

// DeleteManualLyrics removes the manual override.
func (s *Service) DeleteManualLyrics(trackID int64) error {
	_, err := s.db.Exec(`DELETE FROM track_lyrics WHERE track_id = ?`, trackID)
	s.invalidateLyrics(trackID)
	return err
}

func (s *Service) invalidateLyrics(trackID int64) {
	s.lyricsMu.Lock()
	delete(s.lyricsCache, trackID)
	s.lyricsMu.Unlock()
}

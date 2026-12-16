package library

import (
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Lyrics is the resolved lyric document for a track.
type Lyrics struct {
	Content string `json:"content"`
	Source  string `json:"source"` // manual | file | embedded | none
}

// Lyrics resolves lyrics by priority: manual edit, sidecar .lrc next to the
// audio file, then embedded tags.
func (s *Service) Lyrics(track TrackRow) Lyrics {
	var content string
	err := s.db.QueryRow(`SELECT content FROM track_lyrics WHERE track_id = ?`, track.ID).Scan(&content)
	if err == nil && strings.TrimSpace(content) != "" {
		return Lyrics{Content: content, Source: "manual"}
	}
	if lrc := s.sidecarLyrics(track); strings.TrimSpace(lrc) != "" {
		return Lyrics{Content: lrc, Source: "file"}
	}
	if strings.TrimSpace(track.LyricsEmbed) != "" {
		return Lyrics{Content: track.LyricsEmbed, Source: "embedded"}
	}
	return Lyrics{Source: "none"}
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
	pw, err := s.SourcePassword(src)
	if err != nil {
		return ""
	}
	client := newDavClient(src.URL, src.Username, pw)
	remoteRoot := src.RemotePath
	if remoteRoot == "" {
		remoteRoot = "/"
	}
	remoteDir := path.Dir(path.Join("/" + strings.TrimPrefix(track.Path, "/")))
	for _, rel := range []string{lrcRel, base + ".LRC"} {
		p := path.Join("/"+strings.TrimPrefix(remoteRoot, "/"), rel)
		if b, err := client.Read(p); err == nil && len(b) > 0 {
			return string(b)
		}
	}
	// Fall back to listing the directory and matching case-insensitively.
	dir := path.Join("/"+strings.TrimPrefix(remoteRoot, "/"), strings.TrimPrefix(remoteDir, "/"))
	if entries, err := client.ReadDir(dir); err == nil {
		want := strings.ToLower(path.Base(base)) + ".lrc"
		for _, e := range entries {
			if !e.IsDir() && strings.ToLower(e.Name()) == want {
				p := path.Join(dir, e.Name())
				if b, err := client.Read(p); err == nil {
					return string(b)
				}
			}
		}
	}
	return ""
}

// SaveManualLyrics stores an edited lyric document for a track.
func (s *Service) SaveManualLyrics(trackID, userID int64, content string) error {
	if strings.TrimSpace(content) == "" {
		_, err := s.db.Exec(`DELETE FROM track_lyrics WHERE track_id = ?`, trackID)
		return err
	}
	if len(content) > 200*1024 {
		return errors.New("歌词内容过长（上限 200 KB）")
	}
	_, err := s.db.Exec(`INSERT INTO track_lyrics(track_id, content, updated_by, updated_at) VALUES(?,?,?,?)
		ON CONFLICT(track_id) DO UPDATE SET content = excluded.content, updated_by = excluded.updated_by, updated_at = excluded.updated_at`, trackID, content, userID, nowMs())
	return err
}

// DeleteManualLyrics removes the manual override.
func (s *Service) DeleteManualLyrics(trackID int64) error {
	_, err := s.db.Exec(`DELETE FROM track_lyrics WHERE track_id = ?`, trackID)
	return err
}

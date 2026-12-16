package api

import (
	"database/sql"
	"errors"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"yumusic/internal/library"
	"yumusic/internal/version"
)

func (s *Server) handleBootstrap(c *reqCtx) {
	tracks, albums, artists, err := s.loadLibrary(true)
	if err != nil {
		c.fail(http.StatusInternalServerError, "library_error", "读取曲库失败")
		return
	}
	playlists, err := s.loadPlaylists(c.user.ID)
	if err != nil {
		c.fail(http.StatusInternalServerError, "playlist_error", "读取歌单失败")
		return
	}
	device := c.device
	if device == "" {
		device = "default"
	}
	prefs := s.loadPrefs(c.user.ID)
	progress := s.loadProgress(c.user.ID, device)
	if progress == nil {
		progress = &progressDTO{Queue: []string{}, Mode: "order"}
	}
	stats := s.lib.CacheStats()
	c.ok(map[string]any{
		"user":      c.user,
		"version":   version.Version,
		"settings":  s.settings.Public(),
		"tracks":    tracks,
		"albums":    albums,
		"artists":   artists,
		"playlists": playlists,
		"liked":     s.likedIDs(c.user.ID),
		"history":   s.historyList(c.user.ID, 200),
		"progress":  progress,
		"prefs":     prefs,
		"devices":   s.loadDevices(c.user.ID, device),
		"cache":     stats,
	})
}

func (s *Server) routeTracks(c *reqCtx, segs []string) {
	s.requireUser(c, func() {
		if len(segs) == 0 {
			s.handleTrackList(c)
			return
		}
		id, ok := parseInt64(segs[0])
		if !ok {
			c.fail(http.StatusNotFound, "not_found", "曲目不存在")
			return
		}
		if len(segs) == 1 {
			s.handleTrackDetail(c, id)
			return
		}
		switch segs[1] {
		case "lyrics":
			if c.r.Method == http.MethodPut || c.r.Method == http.MethodPost {
				if c.user.Role != "admin" {
					c.fail(http.StatusForbidden, "forbidden", "只有管理员可以编辑歌词")
					return
				}
				s.handleLyricsSave(c, id)
				return
			}
			s.handleLyrics(c, id)
		case "audio":
			s.handleAudioPlan(c, id)
		case "prewarm":
			s.handlePrewarm(c, id)
		case "stream":
			if c.user.Role == "guest" {
				// guests may listen
			}
			track, err := s.lib.GetTrack(id)
			if err != nil {
				c.fail(http.StatusNotFound, "track_not_found", "曲目不存在")
				return
			}
			res := s.lib.ServeStream(c.w, c.r, track.ID)
			if res.Status >= 400 {
				s.logs.Write("warn", "stream", "播放失败：曲目 "+idStr(id)+" 状态 "+strconv.Itoa(res.Status))
			}
		case "transcode":
			s.handleTranscode(c, id)
		default:
			c.fail(http.StatusNotFound, "not_found", "接口不存在")
		}
	})
}

func (s *Server) handleTrackList(c *reqCtx) {
	if c.r.Method != http.MethodGet {
		c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
		return
	}
	q := c.r.URL.Query()
	limit := 100
	offset := 0
	if v, err := strconv.Atoi(q.Get("limit")); err == nil && v > 0 && v <= 500 {
		limit = v
	}
	if v, err := strconv.Atoi(q.Get("offset")); err == nil && v >= 0 {
		offset = v
	}
	tracks, _, _, err := s.loadLibrary(true)
	if err != nil {
		c.fail(http.StatusInternalServerError, "library_error", "读取曲库失败")
		return
	}
	keyword := strings.ToLower(strings.TrimSpace(q.Get("q")))
	filtered := make([]trackDTO, 0, len(tracks))
	for _, t := range tracks {
		if keyword != "" && !strings.Contains(strings.ToLower(t.Title+" "+t.Artist+" "+t.Album), keyword) {
			continue
		}
		if a := q.Get("artist"); a != "" && t.ArtistID != a {
			continue
		}
		if a := q.Get("album"); a != "" && t.AlbumID != a {
			continue
		}
		if g := q.Get("genre"); g != "" && !strings.EqualFold(t.Genre, g) {
			continue
		}
		if y := q.Get("year"); y != "" && strconv.Itoa(t.Year) != y {
			continue
		}
		if src := q.Get("source"); src != "" && t.SourceID != src {
			continue
		}
		filtered = append(filtered, t)
	}
	sortTracks(filtered, q.Get("sort"))
	total := len(filtered)
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	c.ok(map[string]any{"items": filtered[offset:end], "total": total, "limit": limit, "offset": offset})
}

func sortTracks(list []trackDTO, sortBy string) {
	switch sortBy {
	case "title":
		sort.SliceStable(list, func(i, j int) bool { return strings.ToLower(list[i].Title) < strings.ToLower(list[j].Title) })
	case "album":
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].AlbumID != list[j].AlbumID {
				return list[i].AlbumID < list[j].AlbumID
			}
			return list[i].No < list[j].No
		})
	case "plays":
		sort.SliceStable(list, func(i, j int) bool { return list[i].Plays > list[j].Plays })
	}
}

func (s *Server) handleTrackDetail(c *reqCtx, id int64) {
	track, err := s.lib.GetTrack(id)
	if err != nil {
		c.fail(http.StatusNotFound, "track_not_found", "曲目不存在")
		return
	}
	lyr := s.lib.Lyrics(track)
	prefs := s.loadPrefs(c.user.ID)
	needs := library.NeedsTranscode(track, prefs.Quality)
	c.ok(map[string]any{
		"track":          s.trackDTO(track),
		"lyricsSource":   lyr.Source,
		"needsTranscode": needs,
		"metaLocked":     track.MetaLocked,
	})
}

func (s *Server) handleLyrics(c *reqCtx, id int64) {
	track, err := s.lib.GetTrack(id)
	if err != nil {
		c.fail(http.StatusNotFound, "track_not_found", "曲目不存在")
		return
	}
	c.ok(s.lib.Lyrics(track))
}

func (s *Server) handleLyricsSave(c *reqCtx, id int64) {
	if !c.requireWrite() {
		return
	}
	track, err := s.lib.GetTrack(id)
	if err != nil {
		c.fail(http.StatusNotFound, "track_not_found", "曲目不存在")
		return
	}
	var body struct {
		Content string `json:"content"`
	}
	if err := decodeJSON(c.r, &body); err != nil {
		c.fail(http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err := s.lib.SaveManualLyrics(track.ID, c.user.ID, body.Content); err != nil {
		c.fail(http.StatusBadRequest, "lyrics_save_failed", err.Error())
		return
	}
	c.ok(s.lib.Lyrics(track))
}

func (s *Server) handleAudioPlan(c *reqCtx, id int64) {
	track, err := s.lib.GetTrack(id)
	if err != nil {
		c.fail(http.StatusNotFound, "track_not_found", "曲目不存在")
		return
	}
	quality := c.r.URL.Query().Get("quality")
	if quality != "auto" && quality != "original" && quality != "compatible" {
		quality = s.loadPrefs(c.user.ID).Quality
	}
	needs := library.NeedsTranscode(track, quality)
	mode := "direct"
	urlStr := "/api/tracks/" + idStr(id) + "/stream"
	mime := library.MimeForExt(track.Ext)
	if mime == "" {
		mime = "application/octet-stream"
	}
	if needs {
		src, err := s.lib.GetSource(track.SourceID)
		if err != nil {
			c.fail(http.StatusNotFound, "source_missing", "曲源不存在")
			return
		}
		if !src.AllowTranscode {
			c.fail(http.StatusForbidden, "transcode_disabled", "该曲源未开启转码权限，无法播放此格式")
			return
		}
		mode = "transcode"
		urlStr = "/api/tracks/" + idStr(id) + "/transcode"
		mime = "audio/mpeg"
	}
	c.ok(map[string]any{
		"trackId":        idStr(id),
		"mode":           mode,
		"url":            urlStr,
		"mime":           mime,
		"format":         track.Format,
		"durationMs":     track.DurationMs,
		"available":      track.Available,
		"needsTranscode": needs,
	})
}

func (s *Server) handleTranscode(c *reqCtx, id int64) {
	track, err := s.lib.GetTrack(id)
	if err != nil {
		c.fail(http.StatusNotFound, "track_not_found", "曲目不存在")
		return
	}
	if !track.Available {
		c.fail(http.StatusGone, "track_unavailable", "曲目暂时不可用")
		return
	}
	started := time.Now()
	file, err := s.lib.TranscodeFile(c.r.Context(), track)
	elapsed := time.Since(started).Milliseconds()
	if err != nil {
		s.lib.RecordTranscode(track, elapsed, err.Error())
		msg := err.Error()
		code := "transcode_failed"
		status := http.StatusInternalServerError
		if strings.Contains(msg, "未开启转码") {
			code = "transcode_disabled"
			status = http.StatusForbidden
		}
		s.logs.Write("error", "transcode", "转码失败：曲目 "+idStr(id)+" "+msg)
		c.fail(status, code, "兼容版本准备失败："+msg)
		return
	}
	defer file.Close()
	s.lib.RecordTranscode(track, elapsed, "")
	info, err := file.Stat()
	if err != nil {
		c.fail(http.StatusInternalServerError, "transcode_failed", "无法读取转换结果")
		return
	}
	c.w.Header().Set("Content-Type", "audio/mpeg")
	c.w.Header().Set("Accept-Ranges", "bytes")
	c.w.Header().Set("Cache-Control", "private, max-age=0")
	http.ServeContent(c.w, c.r, idStr(id)+".mp3", info.ModTime(), file)
}

func (s *Server) routeAlbums(c *reqCtx, segs []string) {
	s.requireUser(c, func() {
		if len(segs) == 0 {
			_, albums, _, err := s.loadLibrary(true)
			if err != nil {
				c.fail(http.StatusInternalServerError, "library_error", "读取曲库失败")
				return
			}
			c.ok(map[string]any{"items": albums})
			return
		}
		if len(segs) == 2 && segs[1] == "cover" {
			id, ok := parseInt64(segs[0])
			if !ok {
				http.NotFound(c.w, c.r)
				return
			}
			s.lib.ServeCover(c.w, c.r, "album", id)
			return
		}
		c.fail(http.StatusNotFound, "not_found", "接口不存在")
	})
}

func (s *Server) routeArtists(c *reqCtx, segs []string) {
	s.requireUser(c, func() {
		if len(segs) == 2 && segs[1] == "avatar" {
			id, ok := parseInt64(segs[0])
			if !ok {
				http.NotFound(c.w, c.r)
				return
			}
			s.lib.ServeAvatar(c.w, c.r, id)
			return
		}
		if len(segs) == 0 {
			_, _, artists, err := s.loadLibrary(true)
			if err != nil {
				c.fail(http.StatusInternalServerError, "library_error", "读取曲库失败")
				return
			}
			c.ok(map[string]any{"items": artists})
			return
		}
		c.fail(http.StatusNotFound, "not_found", "接口不存在")
	})
}

func (s *Server) routeCovers(c *reqCtx, segs []string) {
	if len(segs) != 2 {
		c.fail(http.StatusNotFound, "not_found", "接口不存在")
		return
	}
	id, ok := parseInt64(segs[1])
	if !ok {
		http.NotFound(c.w, c.r)
		return
	}
	switch segs[0] {
	case "album":
		s.lib.ServeCover(c.w, c.r, "album", id)
	case "track":
		s.lib.ServeCover(c.w, c.r, "track", id)
	default:
		http.NotFound(c.w, c.r)
	}
}

type searchResult struct {
	Tracks    []trackDTO    `json:"tracks"`
	Albums    []albumDTO    `json:"albums"`
	Artists   []artistDTO   `json:"artists"`
	Playlists []playlistDTO `json:"playlists"`
	Folders   []folderDTO   `json:"folders"`
	Total     int           `json:"total"`
}

type folderDTO struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

func normText(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

func (s *Server) handleSearch(c *reqCtx) {
	q := normText(c.r.URL.Query().Get("q"))
	res := searchResult{Tracks: []trackDTO{}, Albums: []albumDTO{}, Artists: []artistDTO{}, Playlists: []playlistDTO{}, Folders: []folderDTO{}}
	if q == "" {
		c.ok(res)
		return
	}
	tracks, albums, artists, err := s.loadLibrary(true)
	if err != nil {
		c.fail(http.StatusInternalServerError, "library_error", "读取曲库失败")
		return
	}
	hit := func(s string) bool { return strings.Contains(normText(s), q) }
	for _, t := range tracks {
		if hit(t.Title) || hit(t.Artist) || hit(t.Album) {
			if len(res.Tracks) < 100 {
				res.Tracks = append(res.Tracks, t)
			}
		}
	}
	for _, a := range albums {
		if hit(a.Title) || hit(a.Artist) {
			res.Albums = append(res.Albums, a)
		}
	}
	for _, a := range artists {
		if hit(a.Name) || hit(a.Genre) {
			res.Artists = append(res.Artists, a)
		}
	}
	if pls, err := s.loadPlaylists(c.user.ID); err == nil {
		for _, p := range pls {
			if hit(p.Name) || hit(p.Desc) {
				res.Playlists = append(res.Playlists, p)
			}
		}
	}
	seen := map[string]bool{}
	for _, t := range tracks {
		parts := strings.Split(strings.Trim(t.Path, "/"), "/")
		for i := 1; i < len(parts)-1; i++ {
			if hit(parts[i]) {
				p := "/" + strings.Join(parts[:i+1], "/")
				if !seen[p] {
					seen[p] = true
					res.Folders = append(res.Folders, folderDTO{Name: parts[i], Path: p})
				}
			}
		}
	}
	res.Total = len(res.Tracks) + len(res.Albums) + len(res.Artists) + len(res.Playlists) + len(res.Folders)
	c.ok(res)
}

var _ = sql.ErrNoRows
var _ = errors.New
var _ = os.Stat

// handlePrewarm warms the upstream connection and a small head buffer for the
// next track. It never downloads a whole file and never starts a transcode.
func (s *Server) handlePrewarm(c *reqCtx, id int64) {
	if c.r.Method != http.MethodGet && c.r.Method != http.MethodPost {
		c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
		return
	}
	track, err := s.lib.GetTrack(id)
	if err != nil {
		c.fail(http.StatusNotFound, "track_not_found", "曲目不存在")
		return
	}
	if !track.Available {
		c.fail(http.StatusGone, "track_unavailable", "曲目暂时不可用")
		return
	}
	quality := c.r.URL.Query().Get("quality")
	if quality != "auto" && quality != "original" && quality != "compatible" {
		quality = s.loadPrefs(c.user.ID).Quality
	}
	if library.NeedsTranscode(track, quality) && !s.lib.TranscodeCached(track) {
		c.ok(map[string]any{"skipped": true, "reason": "transcode", "mode": track.SourceType})
		return
	}
	res, err := s.lib.PrewarmTrack(c.r.Context(), track)
	if err != nil {
		c.fail(http.StatusBadGateway, "prewarm_failed", "预加载失败")
		return
	}
	c.ok(res)
}

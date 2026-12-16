package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"yumusic/internal/backup"
	"yumusic/internal/library"
	"yumusic/internal/settings"
	"yumusic/internal/version"
)

func unescape(s string) (string, error) { return url.PathUnescape(s) }

func (s *Server) routeAdmin(c *reqCtx, segs []string) {
	if len(segs) == 0 {
		c.fail(http.StatusNotFound, "not_found", "接口不存在")
		return
	}
	switch segs[0] {
	case "overview":
		s.adminOverview(c)
	case "sources":
		s.adminSources(c, segs[1:])
	case "scans":
		s.adminScans(c, segs[1:])
	case "tracks":
		s.adminTracks(c, segs[1:])
	case "lyrics":
		s.adminLyrics(c, segs[1:])
	case "users":
		s.adminUsers(c, segs[1:])
	case "settings":
		s.adminSettings(c)
	case "cache":
		s.adminCache(c, segs[1:])
	case "backups":
		s.adminBackups(c, segs[1:])
	case "logs":
		s.adminLogs(c)
	case "diagnostics":
		s.adminDiagnostics(c)
	default:
		c.fail(http.StatusNotFound, "not_found", "接口不存在")
	}
}

type logRow struct {
	ID      int64  `json:"id"`
	At      int64  `json:"at"`
	Level   string `json:"level"`
	Area    string `json:"area"`
	Message string `json:"message"`
}

type pendingItem struct {
	Label string `json:"label"`
	Count int    `json:"count"`
	Href  string `json:"href"`
	Kind  string `json:"kind"`
}

func (s *Server) adminOverview(c *reqCtx) {
	if c.r.Method != http.MethodGet {
		c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
		return
	}
	ov := map[string]any{}
	var tracks, avail, albums, artists, playlists, users, sources, sourcesErr, likes, plays int
	_ = s.db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(available),0) FROM tracks`).Scan(&tracks, &avail)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM albums`).Scan(&albums)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM artists`).Scan(&artists)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM playlists`).Scan(&playlists)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&users)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM sources`).Scan(&sources)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM sources WHERE status = 'error' OR enabled = 0`).Scan(&sourcesErr)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM likes`).Scan(&likes)
	_ = s.db.QueryRow(`SELECT COALESCE(SUM(play_count),0) FROM history`).Scan(&plays)
	var dbSize int64
	if info, err := os.Stat(filepath.Join(s.cfg.DataDir, "yumusic.db")); err == nil {
		dbSize = info.Size()
	}
	var walSize int64
	if info, err := os.Stat(filepath.Join(s.cfg.DataDir, "yumusic.db-wal")); err == nil {
		walSize = info.Size()
	}
	scanning := false
	if srcs, err := s.lib.ListSources(); err == nil {
		for _, src := range srcs {
			if s.lib.IsScanning(src.ID) {
				scanning = true
			}
		}
	}
	var lastScan any
	if job, err := s.lib.LatestJob(0); err == nil {
		lastScan = job
	}
	errorsList := s.recentLogs(5, "error", "")
	pending := []pendingItem{}
	if tracks-avail > 0 {
		pending = append(pending, pendingItem{Label: "失效曲目待清理", Count: tracks - avail, Href: "#/tracks?filter=unavailable", Kind: "warn"})
	}
	if sourcesErr > 0 {
		pending = append(pending, pendingItem{Label: "曲源异常或已停用", Count: sourcesErr, Href: "#/sources", Kind: "bad"})
	}
	ov["tracks"] = tracks
	ov["tracksAvailable"] = avail
	ov["albums"] = albums
	ov["artists"] = artists
	ov["playlists"] = playlists
	ov["users"] = users
	ov["sources"] = sources
	ov["likes"] = likes
	ov["plays"] = plays
	ov["dbSize"] = dbSize + walSize
	ov["cache"] = s.lib.CacheStats()
	ov["version"] = version.Version
	ov["startedAt"] = s.started.UnixMilli()
	ov["uptimeSeconds"] = int64(time.Since(s.started).Seconds())
	ov["scanning"] = scanning
	ov["lastScan"] = lastScan
	ov["recentErrors"] = errorsList
	ov["pending"] = pending
	ov["goVersion"] = goVersion()
	c.ok(ov)
}

func goVersion() string {
	return strings.TrimPrefix(runtimeVersion(), "go")
}

func (s *Server) recentLogs(limit int, level, area string) []logRow {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	q := `SELECT id, at, level, area, message FROM logs WHERE 1=1`
	args := []any{}
	if level != "" {
		q += ` AND level = ?`
		args = append(args, level)
	}
	if area != "" {
		q += ` AND area = ?`
		args = append(args, area)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return []logRow{}
	}
	defer rows.Close()
	out := []logRow{}
	for rows.Next() {
		var r logRow
		if rows.Scan(&r.ID, &r.At, &r.Level, &r.Area, &r.Message) == nil {
			out = append(out, r)
		}
	}
	return out
}

func (s *Server) adminSources(c *reqCtx, segs []string) {
	if len(segs) == 0 {
		switch c.r.Method {
		case http.MethodGet:
			list, err := s.lib.ListSources()
			if err != nil {
				c.fail(http.StatusInternalServerError, "source_error", "读取曲源失败")
				return
			}
			for i := range list {
				list[i].Password = ""
				list[i].Scanning = s.lib.IsScanning(list[i].ID)
			}
			c.ok(map[string]any{"items": list})
		case http.MethodPost:
			var src library.Source
			if err := decodeJSON(c.r, &src); err != nil {
				c.fail(http.StatusBadRequest, "bad_request", err.Error())
				return
			}
			src.Enabled = true
			src.AllowCache = true
			src.AllowTranscode = true
			created, err := s.lib.CreateSource(src)
			if err != nil {
				c.fail(http.StatusBadRequest, "source_create_failed", err.Error())
				return
			}
			created.Password = ""
			writeJSON(c.w, http.StatusCreated, created)
		default:
			c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
		}
		return
	}
	id, ok := parseInt64(segs[0])
	if !ok {
		c.fail(http.StatusNotFound, "not_found", "曲源不存在")
		return
	}
	src, err := s.lib.GetSource(id)
	if err != nil {
		c.fail(http.StatusNotFound, "source_not_found", "曲源不存在")
		return
	}
	if len(segs) == 1 {
		switch c.r.Method {
		case http.MethodGet:
			src.Password = ""
			c.ok(src)
		case http.MethodPut, http.MethodPatch:
			var body library.Source
			if err := decodeJSON(c.r, &body); err != nil {
				c.fail(http.StatusBadRequest, "bad_request", err.Error())
				return
			}
			body.ID = id
			updated, err := s.lib.UpdateSource(body)
			if err != nil {
				c.fail(http.StatusBadRequest, "source_update_failed", err.Error())
				return
			}
			updated.Password = ""
			c.ok(updated)
		case http.MethodDelete:
			if err := s.lib.DeleteSource(id); err != nil {
				c.fail(http.StatusBadRequest, "source_delete_failed", err.Error())
				return
			}
			s.logs.Write("info", "source", "删除曲源："+src.Name)
			c.ok(map[string]any{"ok": true})
		default:
			c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
		}
		return
	}
	switch segs[1] {
	case "test":
		if c.r.Method != http.MethodPost {
			c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
			return
		}
		msg, count, err := s.lib.TestSource(c.r.Context(), src)
		if err != nil {
			s.lib.UpdateSourceStatus(id, "error", err.Error())
			c.fail(http.StatusBadGateway, "source_test_failed", err.Error())
			return
		}
		s.lib.UpdateSourceStatus(id, "ok", msg)
		c.ok(map[string]any{"message": msg, "count": count})
	case "scan":
		if c.r.Method != http.MethodPost {
			c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
			return
		}
		jobID, err := s.lib.StartScan(id)
		if err != nil {
			c.fail(http.StatusConflict, "scan_failed", err.Error())
			return
		}
		c.ok(map[string]any{"jobId": jobID})
	case "enable":
		if c.r.Method != http.MethodPost && c.r.Method != http.MethodPut {
			c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
			return
		}
		var body struct {
			Enabled bool `json:"enabled"`
		}
		if err := decodeJSON(c.r, &body); err != nil {
			c.fail(http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		if err := s.lib.SetSourceEnabled(id, body.Enabled); err != nil {
			c.fail(http.StatusInternalServerError, "source_update_failed", "更新曲源状态失败")
			return
		}
		c.ok(map[string]any{"ok": true, "enabled": body.Enabled})
	case "browse":
		if c.r.Method != http.MethodGet {
			c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
			return
		}
		rel := c.r.URL.Query().Get("path")
		cur, entries, err := s.lib.BrowseSource(c.r.Context(), src, rel)
		if err != nil {
			c.fail(http.StatusBadGateway, "browse_failed", err.Error())
			return
		}
		c.ok(map[string]any{"path": cur, "items": entries})
	case "jobs":
		jobs, err := s.lib.ListJobs(id, 20)
		if err != nil {
			c.fail(http.StatusInternalServerError, "scan_error", "读取扫描记录失败")
			return
		}
		c.ok(map[string]any{"items": jobs})
	default:
		c.fail(http.StatusNotFound, "not_found", "接口不存在")
	}
}

func (s *Server) adminScans(c *reqCtx, segs []string) {
	if c.r.Method != http.MethodGet {
		c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
		return
	}
	var sourceID int64
	if v := c.r.URL.Query().Get("sourceId"); v != "" {
		sourceID, _ = parseInt64(v)
	}
	jobs, err := s.lib.ListJobs(sourceID, 30)
	if err != nil {
		c.fail(http.StatusInternalServerError, "scan_error", "读取扫描记录失败")
		return
	}
	var latest any
	if j, err := s.lib.LatestJob(sourceID); err == nil {
		latest = j
	}
	c.ok(map[string]any{"latest": latest, "items": jobs})
}

type adminTrackItem struct {
	trackDTO
	MetaLocked bool   `json:"metaLocked"`
	SourcePath string `json:"sourcePath"`
}

func (s *Server) adminTracks(c *reqCtx, segs []string) {
	if len(segs) == 0 {
		if c.r.Method != http.MethodGet {
			c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
			return
		}
		q := c.r.URL.Query()
		tracks, _, _, err := s.loadLibrary(false)
		if err != nil {
			c.fail(http.StatusInternalServerError, "library_error", "读取曲库失败")
			return
		}
		keyword := normText(q.Get("q"))
		filter := q.Get("filter")
		locked := map[string]bool{}
		sourcePaths := map[string]string{}
		if rows, err := s.db.Query(`SELECT id, meta_locked, path FROM tracks`); err == nil {
			for rows.Next() {
				var id int64
				var ml int
				var p string
				if rows.Scan(&id, &ml, &p) == nil {
					locked[idStr(id)] = ml != 0
					sourcePaths[idStr(id)] = p
				}
			}
			rows.Close()
		}
		items := []adminTrackItem{}
		for _, t := range tracks {
			if filter == "unavailable" && t.Available {
				continue
			}
			if keyword != "" && !strings.Contains(normText(t.Title+" "+t.Artist+" "+t.Album+" "+t.Path), keyword) {
				continue
			}
			items = append(items, adminTrackItem{trackDTO: t, MetaLocked: locked[t.ID], SourcePath: sourcePaths[t.ID]})
		}
		total := len(items)
		limit := 50
		offset := 0
		if v, err := strconv.Atoi(q.Get("limit")); err == nil && v > 0 && v <= 200 {
			limit = v
		}
		if v, err := strconv.Atoi(q.Get("offset")); err == nil && v >= 0 {
			offset = v
		}
		if offset > total {
			offset = total
		}
		end := offset + limit
		if end > total {
			end = total
		}
		c.ok(map[string]any{"items": items[offset:end], "total": total, "limit": limit, "offset": offset})
		return
	}
	if segs[0] == "cleanup" {
		if c.r.Method != http.MethodPost {
			c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
			return
		}
		n, err := s.lib.CleanupUnavailable()
		if err != nil {
			c.fail(http.StatusInternalServerError, "cleanup_failed", "清理失败")
			return
		}
		s.logs.Write("info", "library", "清理失效曲目记录 "+strconv.FormatInt(n, 10)+" 条")
		c.ok(map[string]any{"removed": n})
		return
	}
	id, ok := parseInt64(segs[0])
	if !ok {
		c.fail(http.StatusNotFound, "not_found", "曲目不存在")
		return
	}
	if len(segs) == 3 && segs[1] == "lyrics" && segs[2] == "extract" {
		if c.r.Method != http.MethodPost {
			c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
			return
		}
		track, err := s.lib.GetTrack(id)
		if err != nil {
			c.fail(http.StatusNotFound, "track_not_found", "曲目不存在")
			return
		}
		text, err := s.lib.ExtractTrackEmbeddedLyrics(c.r.Context(), track)
		if err != nil {
			c.fail(http.StatusBadRequest, "lyrics_extract_failed", "重新提取内嵌歌词失败："+err.Error())
			return
		}
		updated, _ := s.lib.GetTrack(id)
		s.logs.Write("info", "library", "重新提取内嵌歌词：曲目 "+idStr(id))
		c.ok(map[string]any{
			"ok":             true,
			"embedded":       text,
			"embeddedLength": len(text),
			"lyrics":         s.lib.Lyrics(updated),
		})
		return
	}
	if len(segs) == 2 {
		switch segs[1] {
		case "reprocess":
			if c.r.Method != http.MethodPost {
				c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
				return
			}
			if err := s.lib.ReprocessTrack(id); err != nil {
				c.fail(http.StatusBadRequest, "reprocess_failed", err.Error())
				return
			}
			c.ok(map[string]any{"ok": true})
			return
		case "lyrics":
			if c.r.Method == http.MethodPut || c.r.Method == http.MethodPost {
				s.handleLyricsSave(c, id)
				return
			}
			if c.r.Method == http.MethodDelete {
				_ = s.lib.DeleteManualLyrics(id)
				c.ok(map[string]any{"ok": true})
				return
			}
		}
	}
	switch c.r.Method {
	case http.MethodGet:
		track, err := s.lib.GetTrack(id)
		if err != nil {
			c.fail(http.StatusNotFound, "track_not_found", "曲目不存在")
			return
		}
		c.ok(map[string]any{"track": s.trackDTO(track), "metaLocked": track.MetaLocked, "lyrics": s.lib.Lyrics(track), "embeddedLyrics": track.LyricsEmbed})
	case http.MethodPatch, http.MethodPut:
		var body struct {
			Title       string `json:"title"`
			Artist      string `json:"artist"`
			Album       string `json:"album"`
			AlbumArtist string `json:"albumArtist"`
			Genre       string `json:"genre"`
			Year        int    `json:"year"`
			TrackNo     int    `json:"trackNo"`
			DiscNo      int    `json:"discNo"`
		}
		if err := decodeJSON(c.r, &body); err != nil {
			c.fail(http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		if err := s.lib.UpdateTrackMetadata(id, body.Title, body.Artist, body.Album, body.AlbumArtist, body.Genre, body.Year, body.TrackNo, body.DiscNo); err != nil {
			c.fail(http.StatusBadRequest, "track_update_failed", err.Error())
			return
		}
		c.ok(map[string]any{"ok": true})
	case http.MethodDelete:
		if err := s.lib.DeleteTrackRecord(id); err != nil {
			c.fail(http.StatusInternalServerError, "track_delete_failed", "删除失败")
			return
		}
		c.ok(map[string]any{"ok": true})
	default:
		c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
	}
}

// adminLyrics handles batch embedded-lyric re-extraction:
// POST /api/admin/lyrics/extract {"trackIds":["1","2"]} or {"sourceId":1}
// or {} to process the whole library.
func (s *Server) adminLyrics(c *reqCtx, segs []string) {
	if len(segs) != 1 || segs[0] != "extract" {
		c.fail(http.StatusNotFound, "not_found", "接口不存在")
		return
	}
	if c.r.Method != http.MethodPost {
		c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
		return
	}
	var body struct {
		TrackIDs []string `json:"trackIds"`
		SourceID int64    `json:"sourceId"`
	}
	if c.r.ContentLength != 0 {
		if err := decodeJSON(c.r, &body); err != nil {
			c.fail(http.StatusBadRequest, "bad_request", err.Error())
			return
		}
	}
	ids := make([]int64, 0, len(body.TrackIDs))
	for _, raw := range body.TrackIDs {
		if id, ok := parseInt64(raw); ok {
			ids = append(ids, id)
		}
	}
	ctx, cancel := context.WithTimeout(c.r.Context(), 30*time.Minute)
	defer cancel()
	total, updated, failed, err := s.lib.ExtractLyricsForTracks(ctx, ids, body.SourceID)
	if err != nil {
		c.fail(http.StatusInternalServerError, "lyrics_extract_failed", "批量提取歌词失败："+err.Error())
		return
	}
	s.logs.Write("info", "library", fmt.Sprintf("批量重新提取内嵌歌词：共 %d 首，成功 %d，失败 %d", total, updated, failed))
	c.ok(map[string]any{"ok": true, "total": total, "updated": updated, "failed": failed})
}

func (s *Server) adminUsers(c *reqCtx, segs []string) {
	if len(segs) == 0 {
		switch c.r.Method {
		case http.MethodGet:
			users, err := s.auth.ListUsers()
			if err != nil {
				c.fail(http.StatusInternalServerError, "user_error", "读取用户失败")
				return
			}
			c.ok(map[string]any{"items": users})
		case http.MethodPost:
			var body struct {
				Username string `json:"username"`
				Password string `json:"password"`
				Name     string `json:"name"`
				Role     string `json:"role"`
			}
			if err := decodeJSON(c.r, &body); err != nil {
				c.fail(http.StatusBadRequest, "bad_request", err.Error())
				return
			}
			u, err := s.auth.CreateUser(body.Username, body.Password, body.Role, body.Name)
			if err != nil {
				c.fail(http.StatusBadRequest, "user_create_failed", err.Error())
				return
			}
			s.logs.Write("info", "user", "创建用户："+u.Username)
			writeJSON(c.w, http.StatusCreated, u)
		default:
			c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
		}
		return
	}
	id, ok := parseInt64(segs[0])
	if !ok {
		c.fail(http.StatusNotFound, "not_found", "用户不存在")
		return
	}
	if len(segs) == 2 && segs[1] == "reset-password" {
		if c.r.Method != http.MethodPost {
			c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
			return
		}
		pw, err := s.auth.ResetPassword(id)
		if err != nil {
			c.fail(http.StatusBadRequest, "reset_failed", err.Error())
			return
		}
		s.logs.Write("info", "user", "重置用户密码：ID "+strconv.FormatInt(id, 10))
		c.ok(map[string]any{"password": pw})
		return
	}
	switch c.r.Method {
	case http.MethodPatch, http.MethodPut:
		var body struct {
			Name     *string `json:"name"`
			Role     *string `json:"role"`
			Disabled *bool   `json:"disabled"`
		}
		if err := decodeJSON(c.r, &body); err != nil {
			c.fail(http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		if id == c.user.ID && body.Disabled != nil && *body.Disabled {
			c.fail(http.StatusBadRequest, "bad_request", "不能停用当前登录的账号")
			return
		}
		if body.Disabled != nil {
			if err := s.auth.SetUserDisabled(id, *body.Disabled); err != nil {
				c.fail(http.StatusBadRequest, "user_update_failed", err.Error())
				return
			}
		}
		if body.Name != nil || body.Role != nil {
			users, _ := s.auth.ListUsers()
			var curName, curRole string
			for _, u := range users {
				if u.ID == id {
					curName, curRole = u.Name, u.Role
				}
			}
			if body.Name != nil {
				curName = *body.Name
			}
			if body.Role != nil {
				curRole = *body.Role
			}
			if curRole == "" {
				c.fail(http.StatusNotFound, "user_not_found", "用户不存在")
				return
			}
			if err := s.auth.UpdateUser(id, curName, curRole); err != nil {
				c.fail(http.StatusBadRequest, "user_update_failed", err.Error())
				return
			}
		}
		c.ok(map[string]any{"ok": true})
	case http.MethodDelete:
		if id == c.user.ID {
			c.fail(http.StatusBadRequest, "bad_request", "不能删除当前登录的账号")
			return
		}
		if err := s.auth.DeleteUser(id); err != nil {
			c.fail(http.StatusBadRequest, "user_delete_failed", err.Error())
			return
		}
		c.ok(map[string]any{"ok": true})
	default:
		c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
	}
}

func (s *Server) adminSettings(c *reqCtx) {
	switch c.r.Method {
	case http.MethodGet:
		c.ok(s.settings.Get())
	case http.MethodPut, http.MethodPost:
		cur := s.settings.Get()
		var in settings.Values
		raw, err := io.ReadAll(io.LimitReader(c.r.Body, 1<<20))
		if err != nil {
			c.fail(http.StatusBadRequest, "bad_request", "请求内容格式不正确")
			return
		}
		if err := json.Unmarshal(raw, &in); err != nil {
			c.fail(http.StatusBadRequest, "bad_request", "请求内容格式不正确")
			return
		}
		// Older clients may omit prefetchEnabled; keep the current value
		// instead of silently disabling preloading.
		var presence map[string]json.RawMessage
		if json.Unmarshal(raw, &presence) == nil {
			if _, ok := presence["prefetchEnabled"]; !ok {
				in.PrefetchEnabled = cur.PrefetchEnabled
			}
		}
		if in.DefaultTheme != "system" && in.DefaultTheme != "dark" && in.DefaultTheme != "light" {
			in.DefaultTheme = cur.DefaultTheme
		}
		if in.DefaultQuality != "auto" && in.DefaultQuality != "original" && in.DefaultQuality != "compatible" {
			in.DefaultQuality = cur.DefaultQuality
		}
		if err := s.settings.Save(in); err != nil {
			c.fail(http.StatusInternalServerError, "settings_save_failed", "保存设置失败")
			return
		}
		// Apply runtime tunables immediately.
		sv := s.settings.Get()
		s.cfg.TranscodeBitrate = sv.TranscodeBitrate
		s.cfg.CacheLimitMB = sv.CacheLimitMB
		s.cfg.MaxTranscodes = sv.TranscodeConcurrency
		s.lib.SetTranscodeConcurrency(sv.TranscodeConcurrency)
		s.logs.Write("info", "settings", "更新系统设置")
		c.ok(s.settings.Get())
	default:
		c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
	}
}

func (s *Server) adminCache(c *reqCtx, segs []string) {
	if len(segs) > 0 && segs[0] == "clear" {
		if c.r.Method != http.MethodPost {
			c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
			return
		}
		var body struct {
			Scope string `json:"scope"`
		}
		_ = decodeJSON(c.r, &body)
		var freed int64
		if body.Scope == "covers" || body.Scope == "all" || body.Scope == "" {
			n, _ := s.lib.ClearOrphanCovers()
			freed += n
		}
		if body.Scope == "transcode" || body.Scope == "all" || body.Scope == "" {
			n, _ := s.lib.ClearTranscodeCache()
			freed += n
		}
		s.logs.Write("info", "cache", "清理缓存，释放 "+strconv.FormatInt(freed/1024/1024, 10)+" MB")
		c.ok(map[string]any{"freedBytes": freed, "cache": s.lib.CacheStats()})
		return
	}
	if c.r.Method != http.MethodGet {
		c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
		return
	}
	c.ok(s.lib.CacheStats())
}

func (s *Server) adminBackups(c *reqCtx, segs []string) {
	if len(segs) > 0 {
		switch segs[0] {
		case "restore":
			if c.r.Method != http.MethodPost {
				c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
				return
			}
			var body struct {
				Name string `json:"name"`
			}
			if err := decodeJSON(c.r, &body); err != nil {
				c.fail(http.StatusBadRequest, "bad_request", err.Error())
				return
			}
			f, err := s.backups.Restore(body.Name)
			if err != nil {
				s.logs.Write("error", "backup", "恢复备份失败："+err.Error())
				c.fail(http.StatusBadRequest, "restore_failed", err.Error())
				return
			}
			s.settings.Reload()
			s.logs.Write("warn", "backup", "已从备份恢复数据："+f.Name)
			c.ok(map[string]any{"ok": true, "restored": f})
		case "download":
			if c.r.Method != http.MethodGet {
				c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
				return
			}
			name := c.r.URL.Query().Get("name")
			p, err := s.backups.Path(name)
			if err != nil {
				c.fail(http.StatusNotFound, "backup_not_found", err.Error())
				return
			}
			c.w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
			c.w.Header().Set("Content-Type", "application/octet-stream")
			http.ServeFile(c.w, c.r, p)
		case "delete":
			if c.r.Method != http.MethodPost {
				c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
				return
			}
			var body struct {
				Name string `json:"name"`
			}
			if err := decodeJSON(c.r, &body); err != nil {
				c.fail(http.StatusBadRequest, "bad_request", err.Error())
				return
			}
			if err := s.backups.Delete(body.Name); err != nil {
				c.fail(http.StatusBadRequest, "delete_failed", err.Error())
				return
			}
			c.ok(map[string]any{"ok": true})
		default:
			c.fail(http.StatusNotFound, "not_found", "接口不存在")
		}
		return
	}
	switch c.r.Method {
	case http.MethodGet:
		list, err := s.backups.List()
		if err != nil {
			c.fail(http.StatusInternalServerError, "backup_error", "读取备份列表失败")
			return
		}
		st := s.settings.Get()
		c.ok(map[string]any{"items": list, "keep": st.BackupKeep, "intervalHours": st.BackupIntervalHours})
	case http.MethodPost:
		f, err := s.backups.Create("manual")
		if err != nil {
			s.logs.Write("error", "backup", "手动备份失败："+err.Error())
			c.fail(http.StatusInternalServerError, "backup_failed", err.Error())
			return
		}
		s.backups.Prune(s.settings.Get().BackupKeep)
		s.logs.Write("info", "backup", "创建备份："+f.Name)
		writeJSON(c.w, http.StatusCreated, f)
	default:
		c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
	}
}

func (s *Server) adminLogs(c *reqCtx) {
	if c.r.Method != http.MethodGet {
		c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
		return
	}
	q := c.r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	items := s.recentLogs(limit, q.Get("level"), q.Get("area"))
	c.ok(map[string]any{"items": items})
}

func (s *Server) adminDiagnostics(c *reqCtx) {
	if c.r.Method != http.MethodGet {
		c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
		return
	}
	events := []logRow{}
	for _, area := range []string{"stream", "transcode", "scan"} {
		rows := s.recentLogs(20, "", area)
		for _, r := range rows {
			if r.Level == "warn" || r.Level == "error" {
				events = append(events, r)
			}
		}
	}
	sort.Slice(events, func(i, j int) bool { return events[i].At > events[j].At })
	if len(events) > 50 {
		events = events[:50]
	}
	type topTrack struct {
		ID     string `json:"id"`
		Title  string `json:"title"`
		Artist string `json:"artist"`
		Plays  int    `json:"plays"`
	}
	top := []topTrack{}
	rows, err := s.db.Query(`SELECT id, title, artist, play_count FROM tracks WHERE play_count > 0 ORDER BY play_count DESC LIMIT 10`)
	if err == nil {
		for rows.Next() {
			var id int64
			var title, artist string
			var plays int
			if rows.Scan(&id, &title, &artist, &plays) == nil {
				top = append(top, topTrack{ID: idStr(id), Title: title, Artist: artist, Plays: plays})
			}
		}
		rows.Close()
	}
	stats := s.lib.CacheStats()
	var totalPlays int
	_ = s.db.QueryRow(`SELECT COALESCE(SUM(play_count),0) FROM history`).Scan(&totalPlays)
	var failedPlays int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM logs WHERE area IN ('stream','transcode') AND level IN ('warn','error')`).Scan(&failedPlays)
	c.ok(map[string]any{
		"events":      events,
		"topTracks":   top,
		"totalPlays":  totalPlays,
		"failedPlays": failedPlays,
		"cache":       stats,
		"version":     version.Version,
		"playback":    s.playbackDiagnostics(),
	})
}

var (
	_ = errors.New
	_ = sql.ErrNoRows
	_ = backup.File{}
)

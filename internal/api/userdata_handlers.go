package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

func (s *Server) routeLikes(c *reqCtx, segs []string) {
	if len(segs) == 0 {
		c.ok(map[string]any{"items": s.likedIDs(c.user.ID)})
		return
	}
	if !c.requireWrite() {
		return
	}
	id, ok := parseInt64(segs[0])
	if !ok {
		c.fail(http.StatusNotFound, "not_found", "曲目不存在")
		return
	}
	if _, err := s.lib.GetTrack(id); err != nil {
		c.fail(http.StatusNotFound, "track_not_found", "曲目不存在")
		return
	}
	switch c.r.Method {
	case http.MethodPost, http.MethodPut:
		_, err := s.db.Exec(`INSERT INTO likes(user_id, track_id, created_at) VALUES(?,?,?) ON CONFLICT(user_id, track_id) DO NOTHING`, c.user.ID, id, time.Now().UnixMilli())
		if err != nil {
			c.fail(http.StatusInternalServerError, "like_failed", "收藏失败")
			return
		}
		c.ok(map[string]any{"liked": true})
	case http.MethodDelete:
		_, _ = s.db.Exec(`DELETE FROM likes WHERE user_id = ? AND track_id = ?`, c.user.ID, id)
		c.ok(map[string]any{"liked": false})
	default:
		c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
	}
}

func (s *Server) routePlaylists(c *reqCtx, segs []string) {
	if len(segs) == 0 {
		switch c.r.Method {
		case http.MethodGet:
			pls, err := s.loadPlaylists(c.user.ID)
			if err != nil {
				c.fail(http.StatusInternalServerError, "playlist_error", "读取歌单失败")
				return
			}
			c.ok(map[string]any{"items": pls})
		case http.MethodPost:
			if !c.requireWrite() {
				return
			}
			var body struct {
				Name string `json:"name"`
				Desc string `json:"desc"`
			}
			if err := decodeJSON(c.r, &body); err != nil {
				c.fail(http.StatusBadRequest, "bad_request", err.Error())
				return
			}
			pl, err := s.createPlaylist(c.user.ID, body.Name, body.Desc)
			if err != nil {
				c.fail(http.StatusBadRequest, "playlist_create_failed", err.Error())
				return
			}
			writeJSON(c.w, http.StatusCreated, pl)
		default:
			c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
		}
		return
	}
	id, ok := parseInt64(segs[0])
	if !ok {
		c.fail(http.StatusNotFound, "not_found", "歌单不存在")
		return
	}
	pl, err := s.ownedPlaylist(c.user.ID, id)
	if err != nil {
		c.fail(http.StatusNotFound, "playlist_not_found", "歌单不存在")
		return
	}
	if len(segs) == 1 {
		switch c.r.Method {
		case http.MethodGet:
			c.ok(pl)
		case http.MethodPatch, http.MethodPut:
			if !c.requireWrite() {
				return
			}
			s.updatePlaylist(c, pl)
		case http.MethodDelete:
			if !c.requireWrite() {
				return
			}
			_, _ = s.db.Exec(`DELETE FROM playlists WHERE id = ? AND user_id = ?`, id, c.user.ID)
			c.ok(map[string]any{"ok": true})
		default:
			c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
		}
		return
	}
	switch segs[1] {
	case "tracks":
		if !c.requireWrite() {
			return
		}
		if len(segs) == 2 && c.r.Method == http.MethodPost {
			s.addPlaylistTracks(c, pl)
			return
		}
		if len(segs) == 3 && c.r.Method == http.MethodDelete {
			tid, ok := parseInt64(segs[2])
			if !ok {
				c.fail(http.StatusNotFound, "track_not_found", "曲目不存在")
				return
			}
			_, _ = s.db.Exec(`DELETE FROM playlist_tracks WHERE playlist_id = ? AND track_id = ?`, id, tid)
			_, _ = s.db.Exec(`UPDATE playlists SET updated_at = ? WHERE id = ?`, time.Now().UnixMilli(), id)
			c.ok(map[string]any{"ok": true})
			return
		}
	case "order":
		if !c.requireWrite() {
			return
		}
		if c.r.Method == http.MethodPut || c.r.Method == http.MethodPost {
			s.reorderPlaylist(c, pl)
			return
		}
	}
	c.fail(http.StatusNotFound, "not_found", "接口不存在")
}

func (s *Server) createPlaylist(userID int64, name, desc string) (playlistDTO, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return playlistDTO{}, errors.New("歌单名称不能为空")
	}
	if len([]rune(name)) > 60 {
		return playlistDTO{}, errors.New("歌单名称过长")
	}
	now := time.Now().UnixMilli()
	res, err := s.db.Exec(`INSERT INTO playlists(user_id, name, description, created_at, updated_at) VALUES(?,?,?,?,?)`, userID, name, strings.TrimSpace(desc), now, now)
	if err != nil {
		return playlistDTO{}, err
	}
	id, _ := res.LastInsertId()
	return playlistDTO{ID: idStr(id), Name: name, Desc: strings.TrimSpace(desc), TrackIDs: []string{}, Cover: coverDTO{Type: "mosaic", AlbumIDs: []string{}}, CreatedAt: now, UpdatedAt: now}, nil
}

func (s *Server) ownedPlaylist(userID, id int64) (playlistDTO, error) {
	pls, err := s.loadPlaylists(userID)
	if err != nil {
		return playlistDTO{}, err
	}
	for _, p := range pls {
		if p.ID == idStr(id) {
			return p, nil
		}
	}
	return playlistDTO{}, errors.New("not found")
}

func (s *Server) updatePlaylist(c *reqCtx, pl playlistDTO) {
	var body struct {
		Name  *string `json:"name"`
		Desc  *string `json:"desc"`
		Cover *struct {
			Type    string `json:"type"`
			AlbumID string `json:"albumId"`
		} `json:"cover"`
	}
	if err := decodeJSON(c.r, &body); err != nil {
		c.fail(http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	name := pl.Name
	desc := pl.Desc
	if body.Name != nil {
		name = strings.TrimSpace(*body.Name)
		if name == "" {
			c.fail(http.StatusBadRequest, "bad_request", "歌单名称不能为空")
			return
		}
		if len([]rune(name)) > 60 {
			c.fail(http.StatusBadRequest, "bad_request", "歌单名称过长")
			return
		}
	}
	if body.Desc != nil {
		desc = strings.TrimSpace(*body.Desc)
		if len([]rune(desc)) > 200 {
			desc = string([]rune(desc)[:200])
		}
	}
	id, _ := parseInt64(pl.ID)
	_, err := s.db.Exec(`UPDATE playlists SET name = ?, description = ?, updated_at = ? WHERE id = ? AND user_id = ?`, name, desc, time.Now().UnixMilli(), id, c.user.ID)
	if err != nil {
		c.fail(http.StatusInternalServerError, "playlist_update_failed", "保存歌单失败")
		return
	}
	if body.Cover != nil {
		switch body.Cover.Type {
		case "album":
			aid, ok := parseInt64(body.Cover.AlbumID)
			if !ok {
				c.fail(http.StatusBadRequest, "bad_request", "专辑不存在")
				return
			}
			_, _ = s.db.Exec(`UPDATE playlists SET cover_album_id = ?, cover_track_id = NULL WHERE id = ? AND user_id = ?`, aid, id, c.user.ID)
		case "mosaic", "auto":
			_, _ = s.db.Exec(`UPDATE playlists SET cover_album_id = NULL, cover_track_id = NULL WHERE id = ? AND user_id = ?`, id, c.user.ID)
		}
	}
	updated, err := s.ownedPlaylist(c.user.ID, id)
	if err != nil {
		c.fail(http.StatusInternalServerError, "playlist_error", "读取歌单失败")
		return
	}
	c.ok(updated)
}

func (s *Server) addPlaylistTracks(c *reqCtx, pl playlistDTO) {
	var body struct {
		IDs []string `json:"ids"`
	}
	if err := decodeJSON(c.r, &body); err != nil {
		c.fail(http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	id, _ := parseInt64(pl.ID)
	existing := map[string]bool{}
	for _, tid := range pl.TrackIDs {
		existing[tid] = true
	}
	added, dup := 0, 0
	tx, err := s.db.Begin()
	if err != nil {
		c.fail(http.StatusInternalServerError, "playlist_error", "保存歌单失败")
		return
	}
	pos := len(pl.TrackIDs)
	now := time.Now().UnixMilli()
	for _, raw := range body.IDs {
		tid, ok := parseInt64(raw)
		if !ok {
			continue
		}
		if existing[idStr(tid)] {
			dup++
			continue
		}
		if _, err := s.lib.GetTrack(tid); err != nil {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO playlist_tracks(playlist_id, track_id, position, added_at) VALUES(?,?,?,?) ON CONFLICT(playlist_id, track_id) DO NOTHING`, id, tid, pos, now); err != nil {
			dup++
			continue
		}
		existing[idStr(tid)] = true
		pos++
		added++
	}
	if err := tx.Commit(); err != nil {
		c.fail(http.StatusInternalServerError, "playlist_error", "保存歌单失败")
		return
	}
	_, _ = s.db.Exec(`UPDATE playlists SET updated_at = ? WHERE id = ?`, now, id)
	updated, _ := s.ownedPlaylist(c.user.ID, id)
	c.ok(map[string]any{"added": added, "dup": dup, "playlist": updated})
}

func (s *Server) reorderPlaylist(c *reqCtx, pl playlistDTO) {
	var body struct {
		IDs []string `json:"ids"`
	}
	if err := decodeJSON(c.r, &body); err != nil {
		c.fail(http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	have := map[string]bool{}
	for _, id := range pl.TrackIDs {
		have[id] = true
	}
	seen := map[string]bool{}
	order := make([]string, 0, len(body.IDs))
	for _, id := range body.IDs {
		if have[id] && !seen[id] {
			seen[id] = true
			order = append(order, id)
		}
	}
	for _, id := range pl.TrackIDs {
		if !seen[id] {
			order = append(order, id)
		}
	}
	pid, _ := parseInt64(pl.ID)
	tx, err := s.db.Begin()
	if err != nil {
		c.fail(http.StatusInternalServerError, "playlist_error", "保存顺序失败")
		return
	}
	for i, idStrv := range order {
		tid, _ := parseInt64(idStrv)
		if _, err := tx.Exec(`UPDATE playlist_tracks SET position = ? WHERE playlist_id = ? AND track_id = ?`, i, pid, tid); err != nil {
			tx.Rollback()
			c.fail(http.StatusInternalServerError, "playlist_error", "保存顺序失败")
			return
		}
	}
	_, _ = tx.Exec(`UPDATE playlists SET updated_at = ? WHERE id = ?`, time.Now().UnixMilli(), pid)
	if err := tx.Commit(); err != nil {
		c.fail(http.StatusInternalServerError, "playlist_error", "保存顺序失败")
		return
	}
	updated, _ := s.ownedPlaylist(c.user.ID, pid)
	c.ok(updated)
}

func (s *Server) routeHistory(c *reqCtx, segs []string) {
	switch c.r.Method {
	case http.MethodGet:
		c.ok(map[string]any{"items": s.historyList(c.user.ID, 300)})
	case http.MethodPost:
		if !c.requireWrite() {
			return
		}
		var body struct {
			TrackID string `json:"trackId"`
		}
		if err := decodeJSON(c.r, &body); err != nil {
			c.fail(http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		id, ok := parseInt64(body.TrackID)
		if !ok {
			c.fail(http.StatusBadRequest, "bad_request", "曲目不存在")
			return
		}
		if _, err := s.lib.GetTrack(id); err != nil {
			c.fail(http.StatusNotFound, "track_not_found", "曲目不存在")
			return
		}
		now := time.Now().UnixMilli()
		_, _ = s.db.Exec(`INSERT INTO history(user_id, track_id, played_at, play_count) VALUES(?,?,?,1)
			ON CONFLICT(user_id, track_id) DO UPDATE SET played_at = excluded.played_at, play_count = history.play_count + 1`, c.user.ID, id, now)
		_, _ = s.db.Exec(`UPDATE tracks SET play_count = play_count + 1 WHERE id = ?`, id)
		c.ok(map[string]any{"ok": true, "playedAt": now})
	case http.MethodDelete:
		if !c.requireWrite() {
			return
		}
		if len(segs) == 1 {
			id, ok := parseInt64(segs[0])
			if !ok {
				c.fail(http.StatusNotFound, "not_found", "记录不存在")
				return
			}
			_, _ = s.db.Exec(`DELETE FROM history WHERE user_id = ? AND track_id = ?`, c.user.ID, id)
			c.ok(map[string]any{"ok": true})
			return
		}
		_, _ = s.db.Exec(`DELETE FROM history WHERE user_id = ?`, c.user.ID)
		c.ok(map[string]any{"ok": true})
	default:
		c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
	}
}

func (s *Server) routeProgress(c *reqCtx, segs []string) {
	if len(segs) > 0 && segs[0] == "take" {
		if !c.requireWrite() {
			return
		}
		if c.r.Method != http.MethodPost {
			c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
			return
		}
		var body struct {
			DeviceID     string `json:"deviceId"`
			FromDeviceID string `json:"fromDeviceId"`
		}
		if err := decodeJSON(c.r, &body); err != nil {
			c.fail(http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		if body.DeviceID == "" {
			body.DeviceID = c.device
		}
		if body.DeviceID == "" || body.FromDeviceID == "" {
			c.fail(http.StatusBadRequest, "bad_request", "缺少设备信息")
			return
		}
		var tid sql.NullInt64
		var posMs int64
		var queue, mode, ctx, name, kind string
		var idx int
		err := s.db.QueryRow(`SELECT track_id, position_ms, queue, queue_index, mode, ctx_label, device_name, device_kind FROM progress WHERE user_id = ? AND device_id = ?`, c.user.ID, body.FromDeviceID).
			Scan(&tid, &posMs, &queue, &idx, &mode, &ctx, &name, &kind)
		if err != nil {
			c.fail(http.StatusNotFound, "device_not_found", "没有找到该设备的播放记录")
			return
		}
		now := time.Now().UnixMilli()
		_, err = s.db.Exec(`INSERT INTO progress(user_id, device_id, device_name, device_kind, track_id, position_ms, queue, queue_index, mode, ctx_label, updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(user_id, device_id) DO UPDATE SET track_id=excluded.track_id, position_ms=excluded.position_ms, queue=excluded.queue, queue_index=excluded.queue_index, mode=excluded.mode, ctx_label=excluded.ctx_label, updated_at=excluded.updated_at`,
			c.user.ID, body.DeviceID, "此设备", "desktop", tid, posMs, queue, idx, mode, ctx, now)
		if err != nil {
			c.fail(http.StatusInternalServerError, "progress_error", "接续失败")
			return
		}
		c.ok(map[string]any{"progress": s.loadProgress(c.user.ID, body.DeviceID), "devices": s.loadDevices(c.user.ID, body.DeviceID)})
		return
	}
	switch c.r.Method {
	case http.MethodGet:
		device := c.r.URL.Query().Get("deviceId")
		if device == "" {
			device = c.device
		}
		c.ok(map[string]any{"progress": s.loadProgress(c.user.ID, device), "devices": s.loadDevices(c.user.ID, device)})
	case http.MethodPut, http.MethodPost:
		if !c.requireWrite() {
			return
		}
		var body struct {
			DeviceID   string   `json:"deviceId"`
			DeviceName string   `json:"deviceName"`
			DeviceKind string   `json:"deviceKind"`
			TrackID    string   `json:"trackId"`
			Position   float64  `json:"position"`
			Queue      []string `json:"queue"`
			Index      int      `json:"index"`
			Mode       string   `json:"mode"`
			CtxLabel   string   `json:"ctxLabel"`
		}
		if err := decodeJSON(c.r, &body); err != nil {
			c.fail(http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		if body.DeviceID == "" {
			body.DeviceID = c.device
		}
		if body.DeviceID == "" {
			body.DeviceID = "default"
		}
		if len(body.DeviceID) > 64 {
			body.DeviceID = body.DeviceID[:64]
		}
		if body.DeviceName == "" {
			body.DeviceName = "此设备"
		}
		if body.DeviceKind != "mobile" {
			body.DeviceKind = "desktop"
		}
		if body.Mode != "order" && body.Mode != "repeat-all" && body.Mode != "repeat-one" && body.Mode != "shuffle" {
			body.Mode = "order"
		}
		tid, _ := parseInt64(body.TrackID)
		queue := body.Queue
		if queue == nil {
			queue = []string{}
		}
		if len(queue) > 5000 {
			queue = queue[:5000]
		}
		qb, _ := json.Marshal(queue)
		posMs := int64(body.Position * 1000)
		if posMs < 0 {
			posMs = 0
		}
		now := time.Now().UnixMilli()
		_, err := s.db.Exec(`INSERT INTO progress(user_id, device_id, device_name, device_kind, track_id, position_ms, queue, queue_index, mode, ctx_label, updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(user_id, device_id) DO UPDATE SET device_name=excluded.device_name, device_kind=excluded.device_kind, track_id=excluded.track_id, position_ms=excluded.position_ms, queue=excluded.queue, queue_index=excluded.queue_index, mode=excluded.mode, ctx_label=excluded.ctx_label, updated_at=excluded.updated_at`,
			c.user.ID, body.DeviceID, body.DeviceName, body.DeviceKind, tid, posMs, string(qb), body.Index, body.Mode, body.CtxLabel, now)
		if err != nil {
			c.fail(http.StatusInternalServerError, "progress_error", "保存进度失败")
			return
		}
		c.ok(map[string]any{"ok": true, "updatedAt": now})
	default:
		c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
	}
}

func (s *Server) routePrefs(c *reqCtx, segs []string) {
	switch c.r.Method {
	case http.MethodGet:
		c.ok(s.loadPrefs(c.user.ID))
	case http.MethodPut, http.MethodPost:
		if !c.requireWrite() {
			return
		}
		cur := s.loadPrefs(c.user.ID)
		var patch struct {
			Theme      *string            `json:"theme"`
			Quality    *string            `json:"quality"`
			Prefetch   *bool              `json:"prefetch"`
			CacheLimit *int               `json:"cacheLimit"`
			Volume     *float64           `json:"volume"`
			Muted      *bool              `json:"muted"`
			Offsets    map[string]float64 `json:"offsets"`
		}
		if err := decodeJSON(c.r, &patch); err != nil {
			c.fail(http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		if patch.Theme != nil {
			cur.Theme = *patch.Theme
		}
		if patch.Quality != nil {
			cur.Quality = *patch.Quality
		}
		if patch.Prefetch != nil {
			cur.Prefetch = *patch.Prefetch
		}
		if patch.Volume != nil {
			cur.Volume = *patch.Volume
		}
		if patch.Muted != nil {
			cur.Muted = *patch.Muted
		}
		if patch.Offsets != nil {
			for k, v := range patch.Offsets {
				if v == 0 {
					delete(cur.Offsets, k)
				} else {
					cur.Offsets[k] = v
				}
			}
		}
		saved, err := s.savePrefs(c.user.ID, cur)
		if err != nil {
			c.fail(http.StatusInternalServerError, "prefs_error", "保存偏好失败")
			return
		}
		c.ok(saved)
	default:
		c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
	}
}

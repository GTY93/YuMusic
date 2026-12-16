package api

import (
	"database/sql"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"

	"yumusic/internal/library"
)

type trackDTO struct {
	ID             string  `json:"id"`
	Title          string  `json:"title"`
	Artist         string  `json:"artist"`
	ArtistID       string  `json:"artistId"`
	Album          string  `json:"album"`
	AlbumID        string  `json:"albumId"`
	AlbumArtist    string  `json:"albumArtist"`
	Genre          string  `json:"genre"`
	Year           int     `json:"year"`
	No             int     `json:"no"`
	Disc           int     `json:"disc"`
	Duration       float64 `json:"duration"`
	Format         string  `json:"format"`
	Ext            string  `json:"ext"`
	Quality        string  `json:"quality"`
	Bitrate        int     `json:"bitrate"`
	SampleRate     int     `json:"sampleRate"`
	Bits           int     `json:"bits"`
	Size           int64   `json:"size"`
	Source         string  `json:"source"`
	SourceID       string  `json:"sourceId"`
	SourceName     string  `json:"sourceName"`
	Path           string  `json:"path"`
	Added          string  `json:"added"`
	Plays          int     `json:"plays"`
	Available      bool    `json:"available"`
	NeedsTranscode bool    `json:"needsTranscode"`
	Cached         bool    `json:"cached"`
}

type albumDTO struct {
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	Artist       string   `json:"artist"`
	ArtistID     string   `json:"artistId"`
	Year         int      `json:"year"`
	Added        string   `json:"added"`
	Fmt          string   `json:"fmt"`
	Quality      string   `json:"quality"`
	Source       string   `json:"source"`
	TrackIDs     []string `json:"trackIds"`
	CoverVersion string   `json:"coverVersion"`
}

type artistDTO struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Genre string `json:"genre"`
}

type coverDTO struct {
	Type     string   `json:"type"`
	AlbumID  string   `json:"albumId,omitempty"`
	AlbumIDs []string `json:"albumIds,omitempty"`
}

type playlistDTO struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Desc      string   `json:"desc"`
	Cover     coverDTO `json:"cover"`
	TrackIDs  []string `json:"trackIds"`
	CreatedAt int64    `json:"createdAt"`
	UpdatedAt int64    `json:"updatedAt"`
}

type historyDTO struct {
	TrackID string `json:"trackId"`
	At      int64  `json:"at"`
	Count   int    `json:"count,omitempty"`
}

type progressDTO struct {
	TrackID   string   `json:"trackId"`
	Position  float64  `json:"position"`
	Queue     []string `json:"queue"`
	Index     int      `json:"index"`
	Mode      string   `json:"mode"`
	CtxLabel  string   `json:"ctxLabel"`
	UpdatedAt int64    `json:"updatedAt"`
}

type deviceDTO struct {
	ID         string       `json:"id"`
	Name       string       `json:"name"`
	Kind       string       `json:"kind"`
	Current    bool         `json:"current"`
	LastActive int64        `json:"lastActive"`
	Saved      *progressDTO `json:"saved,omitempty"`
}

type prefsDTO struct {
	Theme      string             `json:"theme"`
	Quality    string             `json:"quality"`
	Prefetch   bool               `json:"prefetch"`
	CacheLimit int                `json:"cacheLimit"`
	Volume     float64            `json:"volume"`
	Muted      bool               `json:"muted"`
	Offsets    map[string]float64 `json:"offsets"`
}

func idStr(id int64) string {
	if id == 0 {
		return ""
	}
	return strconv.FormatInt(id, 10)
}

func formatDay(ms int64) string {
	if ms == 0 {
		return ""
	}
	return time.UnixMilli(ms).Format("2006-01-02")
}

func displayFormat(t library.TrackRow) string {
	if t.Format != "" {
		return t.Format
	}
	return strings.ToUpper(t.Ext)
}

func (s *Server) trackDTO(t library.TrackRow) trackDTO {
	virtual := "/音乐/" + t.SourceName
	if t.RelDir != "" {
		virtual += "/" + t.RelDir
	}
	virtual += "/" + t.Filename
	return trackDTO{
		ID:             idStr(t.ID),
		Title:          t.Title,
		Artist:         t.Artist,
		ArtistID:       idStr(t.ArtistID),
		Album:          t.Album,
		AlbumID:        idStr(t.AlbumID),
		AlbumArtist:    t.AlbumArtist,
		Genre:          t.Genre,
		Year:           t.Year,
		No:             t.TrackNo,
		Disc:           t.DiscNo,
		Duration:       float64(t.DurationMs) / 1000,
		Format:         displayFormat(t),
		Ext:            t.Ext,
		Quality:        library.QualityLabel(t.BitsPerSample, t.SampleRate, t.Bitrate),
		Bitrate:        t.Bitrate,
		SampleRate:     t.SampleRate,
		Bits:           t.BitsPerSample,
		Size:           t.Size,
		Source:         t.SourceType,
		SourceID:       idStr(t.SourceID),
		SourceName:     t.SourceName,
		Path:           virtual,
		Added:          formatDay(t.AddedAt),
		Plays:          t.PlayCount,
		Available:      t.Available,
		NeedsTranscode: !library.DirectPlayable(t.Ext),
		Cached:         s.lib.TranscodeCached(t),
	}
}

// loadLibrary returns tracks, albums and artists built from the database.
func (s *Server) loadLibrary(onlyAvailable bool) ([]trackDTO, []albumDTO, []artistDTO, error) {
	rows, err := s.lib.ListTracks()
	if err != nil {
		return nil, nil, nil, err
	}
	tracks := make([]trackDTO, 0, len(rows))
	type albumAgg struct {
		album albumDTO
		added int64
	}
	albumMap := map[string]*albumAgg{}
	albumOrder := []string{}
	for _, r := range rows {
		if onlyAvailable && !r.Available {
			continue
		}
		tracks = append(tracks, s.trackDTO(r))
		if r.AlbumID != 0 {
			aid := idStr(r.AlbumID)
			ag, ok := albumMap[aid]
			if !ok {
				ag = &albumAgg{album: albumDTO{
					ID: aid, Title: r.Album, Artist: r.AlbumArtist, ArtistID: idStr(r.ArtistID), Year: r.Year,
					Fmt: displayFormat(r), Quality: library.QualityLabel(r.BitsPerSample, r.SampleRate, r.Bitrate),
					Source: r.SourceType, TrackIDs: []string{}, CoverVersion: r.CoverFile,
				}}
				albumMap[aid] = ag
				albumOrder = append(albumOrder, aid)
			}
			ag.album.TrackIDs = append(ag.album.TrackIDs, idStr(r.ID))
			if r.AddedAt > ag.added {
				ag.added = r.AddedAt
			}
			if ag.album.Year == 0 && r.Year > 0 {
				ag.album.Year = r.Year
			}
		}
	}
	albums := make([]albumDTO, 0, len(albumOrder))
	for _, id := range albumOrder {
		ag := albumMap[id]
		ag.album.Added = formatDay(ag.added)
		albums = append(albums, ag.album)
	}
	// Cover files come from the albums table (may be filled after tracks were loaded).
	if crows, err := s.db.Query(`SELECT id, cover_file FROM albums`); err == nil {
		covers := map[string]string{}
		for crows.Next() {
			var id int64
			var cf string
			if crows.Scan(&id, &cf) == nil {
				covers[idStr(id)] = cf
			}
		}
		crows.Close()
		for i := range albums {
			if cf := covers[albums[i].ID]; cf != "" {
				albums[i].CoverVersion = cf
			}
		}
	}
	arows, err := s.db.Query(`SELECT id, name, genre FROM artists ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, nil, nil, err
	}
	defer arows.Close()
	artists := []artistDTO{}
	for arows.Next() {
		var id int64
		var name, genre string
		if err := arows.Scan(&id, &name, &genre); err != nil {
			return nil, nil, nil, err
		}
		artists = append(artists, artistDTO{ID: idStr(id), Name: name, Genre: genre})
	}
	return tracks, albums, artists, arows.Err()
}

func (s *Server) loadPlaylists(userID int64) ([]playlistDTO, error) {
	rows, err := s.db.Query(`SELECT id, name, description, COALESCE(cover_track_id,0), COALESCE(cover_album_id,0), created_at, updated_at FROM playlists WHERE user_id = ? ORDER BY updated_at DESC, id DESC`, userID)
	if err != nil {
		return nil, err
	}
	out := []playlistDTO{}
	ids := []int64{}
	for rows.Next() {
		var id, ct, ca, created, updated int64
		var name, desc string
		if err := rows.Scan(&id, &name, &desc, &ct, &ca, &created, &updated); err != nil {
			rows.Close()
			return nil, err
		}
		pl := playlistDTO{ID: idStr(id), Name: name, Desc: desc, TrackIDs: []string{}, CreatedAt: created, UpdatedAt: updated, Cover: coverDTO{Type: "mosaic", AlbumIDs: []string{}}}
		if ca != 0 {
			pl.Cover = coverDTO{Type: "album", AlbumID: idStr(ca)}
		}
		out = append(out, pl)
		ids = append(ids, id)
	}
	rows.Close()
	for i, id := range ids {
		trows, err := s.db.Query(`SELECT pt.track_id, COALESCE(t.album_id,0) FROM playlist_tracks pt LEFT JOIN tracks t ON t.id = pt.track_id WHERE pt.playlist_id = ? ORDER BY pt.position, pt.added_at`, id)
		if err != nil {
			continue
		}
		albums := []string{}
		seen := map[string]bool{}
		for trows.Next() {
			var tid, aid int64
			if trows.Scan(&tid, &aid) == nil {
				out[i].TrackIDs = append(out[i].TrackIDs, idStr(tid))
				if aid != 0 && !seen[idStr(aid)] && len(albums) < 4 {
					seen[idStr(aid)] = true
					albums = append(albums, idStr(aid))
				}
			}
		}
		trows.Close()
		if out[i].Cover.Type == "mosaic" {
			out[i].Cover.AlbumIDs = albums
		}
	}
	return out, nil
}

func (s *Server) likedIDs(userID int64) []string {
	rows, err := s.db.Query(`SELECT track_id FROM likes WHERE user_id = ? ORDER BY created_at DESC`, userID)
	if err != nil {
		return []string{}
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			out = append(out, idStr(id))
		}
	}
	return out
}

func (s *Server) historyList(userID int64, limit int) []historyDTO {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.db.Query(`SELECT track_id, played_at, play_count FROM history WHERE user_id = ? ORDER BY played_at DESC LIMIT ?`, userID, limit)
	if err != nil {
		return []historyDTO{}
	}
	defer rows.Close()
	out := []historyDTO{}
	for rows.Next() {
		var id int64
		var at int64
		var cnt int
		if rows.Scan(&id, &at, &cnt) == nil {
			out = append(out, historyDTO{TrackID: idStr(id), At: at, Count: cnt})
		}
	}
	return out
}

func (s *Server) loadPrefs(userID int64) prefsDTO {
	def := s.settings.Get()
	p := prefsDTO{Theme: def.DefaultTheme, Quality: def.DefaultQuality, Prefetch: true, CacheLimit: def.CacheLimitMB / 1024, Volume: 0.8, Offsets: map[string]float64{}}
	if p.CacheLimit < 1 {
		p.CacheLimit = 1
	}
	var raw string
	if err := s.db.QueryRow(`SELECT data FROM user_prefs WHERE user_id = ?`, userID).Scan(&raw); err == nil && raw != "" {
		_ = json.Unmarshal([]byte(raw), &p)
		if p.Offsets == nil {
			p.Offsets = map[string]float64{}
		}
		if p.Theme == "" {
			p.Theme = "system"
		}
		if p.Quality == "" {
			p.Quality = "auto"
		}
	}
	return p
}

func (s *Server) savePrefs(userID int64, p prefsDTO) (prefsDTO, error) {
	if p.Theme != "system" && p.Theme != "dark" && p.Theme != "light" {
		p.Theme = "system"
	}
	if p.Quality != "auto" && p.Quality != "original" && p.Quality != "compatible" {
		p.Quality = "auto"
	}
	if p.Volume < 0 {
		p.Volume = 0
	}
	if p.Volume > 1 {
		p.Volume = 1
	}
	if p.Offsets == nil {
		p.Offsets = map[string]float64{}
	}
	if len(p.Offsets) > 2000 {
		p.Offsets = map[string]float64{}
	}
	b, err := json.Marshal(p)
	if err != nil {
		return p, err
	}
	_, err = s.db.Exec(`INSERT INTO user_prefs(user_id, data, updated_at) VALUES(?,?,?) ON CONFLICT(user_id) DO UPDATE SET data = excluded.data, updated_at = excluded.updated_at`, userID, string(b), time.Now().UnixMilli())
	return p, err
}

func (s *Server) loadProgress(userID int64, deviceID string) *progressDTO {
	if deviceID == "" {
		return nil
	}
	var p progressDTO
	var tid sql.NullInt64
	var queue string
	var posMs int64
	err := s.db.QueryRow(`SELECT track_id, position_ms, queue, queue_index, mode, ctx_label, updated_at FROM progress WHERE user_id = ? AND device_id = ?`, userID, deviceID).
		Scan(&tid, &posMs, &queue, &p.Index, &p.Mode, &p.CtxLabel, &p.UpdatedAt)
	if err != nil {
		return nil
	}
	p.TrackID = idStr(tid.Int64)
	p.Position = float64(posMs) / 1000
	p.Queue = []string{}
	_ = json.Unmarshal([]byte(queue), &p.Queue)
	return &p
}

func (s *Server) loadDevices(userID int64, currentDevice string) []deviceDTO {
	rows, err := s.db.Query(`SELECT device_id, device_name, device_kind, track_id, position_ms, queue, queue_index, mode, ctx_label, updated_at FROM progress WHERE user_id = ? ORDER BY updated_at DESC LIMIT 20`, userID)
	if err != nil {
		return []deviceDTO{}
	}
	defer rows.Close()
	out := []deviceDTO{}
	for rows.Next() {
		var id, name, kind, queue, mode, ctx string
		var tid sql.NullInt64
		var posMs int64
		var idx int
		var updated int64
		if err := rows.Scan(&id, &name, &kind, &tid, &posMs, &queue, &idx, &mode, &ctx, &updated); err != nil {
			continue
		}
		d := deviceDTO{ID: id, Name: name, Kind: kind, Current: id == currentDevice, LastActive: updated}
		if tid.Valid && tid.Int64 != 0 && id != currentDevice {
			sp := &progressDTO{TrackID: idStr(tid.Int64), Position: float64(posMs) / 1000, Queue: []string{}, Index: idx, Mode: mode, CtxLabel: ctx, UpdatedAt: updated}
			_ = json.Unmarshal([]byte(queue), &sp.Queue)
			d.Saved = sp
		}
		out = append(out, d)
	}
	if currentDevice != "" {
		found := false
		for _, d := range out {
			if d.Current {
				found = true
				break
			}
		}
		if !found {
			out = append([]deviceDTO{{ID: currentDevice, Name: "此设备", Kind: "desktop", Current: true, LastActive: time.Now().UnixMilli()}}, out...)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Current && !out[j].Current })
	return out
}

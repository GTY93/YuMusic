package library

import (
	"database/sql"
	"errors"
	"strings"
)

// TrackRow is the full database representation of a track joined with its
// source metadata.
type TrackRow struct {
	ID            int64
	SourceID      int64
	SourceType    string
	SourceName    string
	Path          string
	RelDir        string
	Filename      string
	Title         string
	Artist        string
	ArtistID      int64
	Album         string
	AlbumID       int64
	AlbumArtist   string
	Genre         string
	Year          int
	TrackNo       int
	DiscNo        int
	DurationMs    int64
	Format        string
	Ext           string
	Bitrate       int
	SampleRate    int
	BitsPerSample int
	Size          int64
	Mtime         int64
	ETag          string
	CoverFile     string
	LyricsEmbed   string
	Available     bool
	MetaLocked    bool
	AddedAt       int64
	UpdatedAt     int64
	PlayCount     int
}

const trackCols = `t.id, t.source_id, s.type, s.name, t.path, t.rel_dir, t.filename, t.title, t.artist, COALESCE(t.artist_id,0),
	t.album, COALESCE(t.album_id,0), t.album_artist, t.genre, t.year, t.track_no, t.disc_no, t.duration_ms, t.format, t.ext,
	t.bitrate, t.sample_rate, t.bits_per_sample, t.size, t.mtime, t.etag, t.cover_file, t.lyrics_embedded, t.available, t.meta_locked,
	t.added_at, t.updated_at, t.play_count`

func scanTrack(sc interface{ Scan(...any) error }) (TrackRow, error) {
	var t TrackRow
	var avail, locked int
	err := sc.Scan(&t.ID, &t.SourceID, &t.SourceType, &t.SourceName, &t.Path, &t.RelDir, &t.Filename, &t.Title, &t.Artist, &t.ArtistID,
		&t.Album, &t.AlbumID, &t.AlbumArtist, &t.Genre, &t.Year, &t.TrackNo, &t.DiscNo, &t.DurationMs, &t.Format, &t.Ext,
		&t.Bitrate, &t.SampleRate, &t.BitsPerSample, &t.Size, &t.Mtime, &t.ETag, &t.CoverFile, &t.LyricsEmbed, &avail, &locked,
		&t.AddedAt, &t.UpdatedAt, &t.PlayCount)
	t.Available = avail != 0
	t.MetaLocked = locked != 0
	return t, err
}

// GetTrack loads one track by id.
func (s *Service) GetTrack(id int64) (TrackRow, error) {
	row := s.db.QueryRow(`SELECT `+trackCols+` FROM tracks t JOIN sources s ON s.id = t.source_id WHERE t.id = ?`, id)
	t, err := scanTrack(row)
	if errors.Is(err, sql.ErrNoRows) {
		return t, errors.New("曲目不存在")
	}
	return t, err
}

// ListTracks returns all tracks ordered by album and track number.
func (s *Service) ListTracks() ([]TrackRow, error) {
	rows, err := s.db.Query(`SELECT ` + trackCols + ` FROM tracks t JOIN sources s ON s.id = t.source_id ORDER BY t.album_id, t.disc_no, t.track_no, t.title`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TrackRow{}
	for rows.Next() {
		t, err := scanTrack(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// TrackIDsByAlbum returns ordered track ids for an album.
func (s *Service) TrackIDsByAlbum(albumID int64) []int64 {
	rows, err := s.db.Query(`SELECT id FROM tracks WHERE album_id = ? AND available = 1 ORDER BY disc_no, track_no, title`, albumID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	return ids
}

// TrackIDsByArtist returns track ids for an artist.
func (s *Service) TrackIDsByArtist(artistID int64) []int64 {
	rows, err := s.db.Query(`SELECT id FROM tracks WHERE artist_id = ? AND available = 1 ORDER BY album_id, disc_no, track_no`, artistID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	return ids
}

// UpdateTrackMetadata applies admin edits. Only whitelisted columns are
// updated and the record is locked against being overwritten by future scans.
func (s *Service) UpdateTrackMetadata(id int64, title, artist, album, albumArtist, genre string, year, trackNo, discNo int) error {
	cur, err := s.GetTrack(id)
	if err != nil {
		return err
	}
	title = strings.TrimSpace(title)
	artist = strings.TrimSpace(artist)
	album = strings.TrimSpace(album)
	if title == "" {
		title = cur.Title
	}
	if artist == "" {
		artist = "未知歌手"
	}
	if album == "" {
		album = "未知专辑"
	}
	if albumArtist == "" {
		albumArtist = artist
	}
	artistID, err := s.ensureArtist(artist, genre)
	if err != nil {
		return err
	}
	albumID, err := s.ensureAlbum(album, artistID, albumArtist, year)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`UPDATE tracks SET title=?, artist=?, artist_id=?, album=?, album_id=?, album_artist=?, genre=?, year=?, track_no=?, disc_no=?, meta_locked=1, updated_at=? WHERE id=?`,
		title, artist, artistID, album, albumID, albumArtist, genre, year, trackNo, discNo, nowMs(), id)
	return err
}

// ReprocessTrack re-reads metadata from the original file, replacing manual
// edits (used by "重新读取元数据").
func (s *Service) ReprocessTrack(id int64) error {
	cur, err := s.GetTrack(id)
	if err != nil {
		return err
	}
	src, err := s.GetSource(cur.SourceID)
	if err != nil {
		return err
	}
	var input string
	var headers map[string]string
	if src.Type == "local" {
		input, err = safeJoin(src.RootPath, cur.Path)
		if err != nil {
			return err
		}
	} else {
		pw, _ := s.SourcePassword(src)
		input = joinURL(src.URL, src.RemotePath, cur.Path)
		headers = basicHeaders(src.Username, pw)
	}
	pr, err := Probe(contextTODO(), input, headers)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`UPDATE tracks SET meta_locked=0 WHERE id=?`, id)
	if err != nil {
		return err
	}
	coverFile := cur.CoverFile
	if pr.HasCover && src.Type == "local" {
		name := coverName(src.ID, cur.Path)
		if ExtractCover(contextTODO(), input, joinLocal(s.cfg.DataDir, "covers/"+name), nil) == nil {
			coverFile = name
		}
	}
	return s.upsertTrack(src, cur.Path, cur.Size, cur.Mtime, cur.ETag, pr, coverFile, false)
}

// DeleteTrackRecord removes the library record only; the original file stays.
func (s *Service) DeleteTrackRecord(id int64) error {
	_, err := s.db.Exec(`DELETE FROM tracks WHERE id = ?`, id)
	if err == nil {
		_, _ = s.db.Exec(`DELETE FROM artists WHERE id NOT IN (SELECT DISTINCT artist_id FROM tracks WHERE artist_id IS NOT NULL)`)
		_, _ = s.db.Exec(`DELETE FROM albums WHERE id NOT IN (SELECT DISTINCT album_id FROM tracks WHERE album_id IS NOT NULL)`)
	}
	return err
}

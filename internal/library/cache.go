package library

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/studio-b12/gowebdav"
)

const (
	sourceCacheTTL = 30 * time.Second
	headCacheTTL   = 10 * time.Minute
	headCacheBytes = 256 * 1024
	headCacheMax   = 4
)

type cachedSource struct {
	src Source
	pw  string
	at  time.Time
}

type davClientEntry struct {
	key    string
	client *gowebdav.Client
}

type headEntry struct {
	data     []byte
	total    int64
	at       time.Time
	etag     string
	complete bool // the cached bytes cover the whole file
}

type lyricsCacheEntry struct {
	lyr Lyrics
	at  time.Time
}

type coverCacheEntry struct {
	name string
	at   time.Time
}

type dirCacheEntry struct {
	names []string
	at    time.Time
}

// PlaybackMetric is one upstream or transcode timing record exposed in the
// admin diagnostics page.
type PlaybackMetric struct {
	At           int64  `json:"at"`
	TrackID      int64  `json:"trackId,omitempty"`
	SourceID     int64  `json:"sourceId,omitempty"`
	SourceType   string `json:"sourceType"`
	Kind         string `json:"kind"` // stream | prewarm | transcode
	Status       int    `json:"status"`
	TotalMs      int64  `json:"totalMs"`
	ConnectMs    int64  `json:"connectMs"`
	TLSMs        int64  `json:"tlsMs"`
	TTFBMs       int64  `json:"ttfbMs"`
	Reused       bool   `json:"reused"`
	HeadCacheHit bool   `json:"headCacheHit,omitempty"`
	Bytes        int64  `json:"bytes"`
	Error        string `json:"error,omitempty"`
}

// UpstreamSummary aggregates connection reuse and latency information.
type UpstreamSummary struct {
	Requests       int64            `json:"requests"`
	Reused         int64            `json:"reused"`
	ReuseRate      float64          `json:"reuseRate"`
	HeadCacheHits  int64            `json:"headCacheHits"`
	ActiveStreams  int64            `json:"activeStreams"`
	HeadCacheItems int              `json:"headCacheItems"`
	HeadCacheBytes int              `json:"headCacheBytes"`
	AvgTTFBMs      float64          `json:"avgTtfbMs"`
	AvgTotalMs     float64          `json:"avgTotalMs"`
	IdleConns      int              `json:"idleConns"`
	Recent         []PlaybackMetric `json:"recent"`
}

// PrewarmResult reports the outcome of a lightweight next-track warmup.
type PrewarmResult struct {
	Mode       string `json:"mode"`
	Skipped    bool   `json:"skipped,omitempty"`
	Reason     string `json:"reason,omitempty"`
	Bytes      int    `json:"bytes"`
	TotalBytes int64  `json:"totalBytes"`
	TotalMs    int64  `json:"totalMs"`
	TTFBMs     int64  `json:"ttfbMs"`
	Reused     bool   `json:"reused"`
	Cached     bool   `json:"cached,omitempty"`
}

// invalidateSource drops cached connection and credential data after a source
// is edited, disabled or deleted.
func (s *Service) invalidateSource(id int64) {
	s.srcMu.Lock()
	delete(s.srcCache, id)
	s.srcMu.Unlock()
	s.davMu.Lock()
	delete(s.davClients, id)
	s.davMu.Unlock()
	s.headMu.Lock()
	s.heads = map[int64]*headEntry{}
	s.headOrder = nil
	s.headMu.Unlock()
	s.lyricsMu.Lock()
	s.lyricsCache = map[int64]lyricsCacheEntry{}
	s.lyricsMu.Unlock()
	s.dirMu.Lock()
	s.dirCache = map[string]dirCacheEntry{}
	s.dirMu.Unlock()
	s.coverMu.Lock()
	s.coverCache = map[int64]coverCacheEntry{}
	s.coverMu.Unlock()
}

// sourceWithPassword returns a source row together with its decrypted password,
// using a short-lived in-memory cache so streaming does not hit the database
// and AES decryption on every request.
func (s *Service) sourceWithPassword(id int64) (Source, string, error) {
	s.srcMu.Lock()
	if c, ok := s.srcCache[id]; ok && time.Since(c.at) < sourceCacheTTL {
		s.srcMu.Unlock()
		return c.src, c.pw, nil
	}
	s.srcMu.Unlock()
	src, err := s.GetSource(id)
	if err != nil {
		return src, "", err
	}
	pw, err := s.SourcePassword(src)
	if err != nil {
		return src, "", err
	}
	s.srcMu.Lock()
	s.srcCache[id] = cachedSource{src: src, pw: pw, at: time.Now()}
	s.srcMu.Unlock()
	return src, pw, nil
}

// davClientFor returns a cached gowebdav client for a source. All clients share
// the process-wide transport so TCP/TLS connections are kept alive and reused.
func (s *Service) davClientFor(src Source, pw string) *gowebdav.Client {
	key := src.URL + "\x00" + src.Username + "\x00" + pw
	s.davMu.Lock()
	defer s.davMu.Unlock()
	if e, ok := s.davClients[src.ID]; ok && e.key == key && e.client != nil {
		return e.client
	}
	c := newDavClient(src.URL, src.Username, pw)
	s.davClients[src.ID] = &davClientEntry{key: key, client: c}
	return c
}

func (s *Service) getHead(trackID int64) (*headEntry, bool) {
	s.headMu.Lock()
	defer s.headMu.Unlock()
	e, ok := s.heads[trackID]
	if !ok || time.Since(e.at) > headCacheTTL || len(e.data) == 0 {
		return nil, false
	}
	return e, true
}

func (s *Service) putHead(trackID int64, data []byte, total int64, etag string, complete bool) {
	if len(data) == 0 || total <= 0 {
		return
	}
	if int64(len(data)) > headCacheBytes {
		data = data[:headCacheBytes]
	}
	cp := make([]byte, len(data))
	copy(cp, data)
	s.headMu.Lock()
	defer s.headMu.Unlock()
	if s.heads == nil {
		s.heads = map[int64]*headEntry{}
	}
	if _, exists := s.heads[trackID]; !exists {
		s.headOrder = append(s.headOrder, trackID)
	}
	s.heads[trackID] = &headEntry{data: cp, total: total, at: time.Now(), etag: etag, complete: complete}
	for len(s.headOrder) > headCacheMax {
		old := s.headOrder[0]
		s.headOrder = s.headOrder[1:]
		if old != trackID {
			delete(s.heads, old)
		}
	}
}

func (s *Service) recordMetric(m PlaybackMetric) {
	if m.At == 0 {
		m.At = time.Now().UnixMilli()
	}
	s.metricMu.Lock()
	s.metrics = append(s.metrics, m)
	if len(s.metrics) > 120 {
		s.metrics = s.metrics[len(s.metrics)-120:]
	}
	s.metricMu.Unlock()
}

// RecentMetrics returns the most recent upstream/transcode metrics, newest first.
func (s *Service) RecentMetrics(limit int) []PlaybackMetric {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	s.metricMu.Lock()
	defer s.metricMu.Unlock()
	n := len(s.metrics)
	if n > limit {
		n = limit
	}
	out := make([]PlaybackMetric, 0, n)
	for i := len(s.metrics) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, s.metrics[i])
	}
	return out
}

// UpstreamStats summarises connection reuse, latency and cache state for the
// diagnostics page.
func (s *Service) UpstreamStats() UpstreamSummary {
	out := UpstreamSummary{Recent: s.RecentMetrics(15)}
	s.metricMu.Lock()
	var sumTTFB, sumTotal int64
	for _, m := range s.metrics {
		if m.Kind == "transcode" || m.SourceType != "webdav" {
			continue
		}
		if m.HeadCacheHit {
			out.HeadCacheHits++
			continue
		}
		out.Requests++
		if m.Reused {
			out.Reused++
		}
		sumTTFB += m.TTFBMs
		sumTotal += m.TotalMs
	}
	s.metricMu.Unlock()
	if out.Requests > 0 {
		out.ReuseRate = float64(out.Reused) / float64(out.Requests)
		out.AvgTTFBMs = float64(sumTTFB) / float64(out.Requests)
		out.AvgTotalMs = float64(sumTotal) / float64(out.Requests)
	}
	out.ActiveStreams = s.activeStreams.Load()
	s.headMu.Lock()
	out.HeadCacheItems = len(s.heads)
	for _, e := range s.heads {
		out.HeadCacheBytes += len(e.data)
	}
	s.headMu.Unlock()
	return out
}

// RecordTranscode records a transcode timing metric.
func (s *Service) RecordTranscode(track TrackRow, ms int64, errMsg string) {
	status := 200
	if errMsg != "" {
		status = 500
	}
	s.recordMetric(PlaybackMetric{
		TrackID: track.ID, SourceID: track.SourceID, SourceType: track.SourceType,
		Kind: "transcode", Status: status, TotalMs: ms, Error: errMsg,
	})
}

// PrewarmTrack opens a small ranged upstream request for the next track and
// keeps the first chunk in a bounded in-memory head cache. It never downloads
// the whole file and never starts a transcode.
func (s *Service) PrewarmTrack(ctx context.Context, track TrackRow) (PrewarmResult, error) {
	res := PrewarmResult{}
	if !track.Available {
		return res, errors.New("track unavailable")
	}
	src, pw, err := s.sourceWithPassword(track.SourceID)
	if err != nil {
		return res, errors.New("source unavailable")
	}
	res.Mode = src.Type
	if !src.Enabled {
		return res, errors.New("source disabled")
	}
	if src.Type == "local" {
		res.TotalMs = 0
		return res, nil
	}
	if e, ok := s.getHead(track.ID); ok {
		res.Cached = true
		res.Bytes = len(e.data)
		res.TotalBytes = e.total
		return res, nil
	}
	remote := joinURL(src.URL, src.RemotePath, track.Path)
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	hdr := http.Header{}
	hdr.Set("Range", "bytes=0-"+strconv.Itoa(headCacheBytes-1))
	start := time.Now()
	resp, tr, err := doUpstream(ctx, http.MethodGet, remote, hdr, src.Username, pw)
	if err != nil {
		s.recordMetric(PlaybackMetric{TrackID: track.ID, SourceID: src.ID, SourceType: src.Type, Kind: "prewarm", Status: 0, TotalMs: time.Since(start).Milliseconds(), Error: err.Error()})
		return res, err
	}
	defer resp.Body.Close()
	connectMs, tlsMs, ttfbMs, reused := tr.snapshot()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		err = errors.New("upstream status " + strconv.Itoa(resp.StatusCode))
		s.recordMetric(PlaybackMetric{TrackID: track.ID, SourceID: src.ID, SourceType: src.Type, Kind: "prewarm", Status: resp.StatusCode, TotalMs: time.Since(start).Milliseconds(), TTFBMs: ttfbMs, ConnectMs: connectMs, TLSMs: tlsMs, Reused: reused, Error: err.Error()})
		return res, err
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, headCacheBytes))
	total := int64(0)
	complete := false
	if resp.StatusCode == http.StatusPartialContent {
		total = parseContentRangeTotal(resp.Header.Get("Content-Range"))
		if total > 0 && int64(len(body)) <= total {
			complete = int64(len(body)) >= total
		}
	} else {
		// Upstream ignored Range and sent the whole file. Only cache it when the
		// entire object fits in the bounded head buffer; otherwise caching a
		// truncated prefix would break later Range continuation.
		if n, err := strconv.ParseInt(resp.Header.Get("Content-Length"), 10, 64); err == nil && n > 0 {
			total = n
			if int64(len(body)) == total {
				complete = true
			} else {
				total = 0
			}
		}
	}
	if total > 0 && len(body) > 0 {
		s.putHead(track.ID, body, total, resp.Header.Get("ETag"), complete)
	}
	res.Bytes = len(body)
	res.TotalBytes = total
	res.TotalMs = time.Since(start).Milliseconds()
	res.TTFBMs = ttfbMs
	res.Reused = reused
	s.recordMetric(PlaybackMetric{
		TrackID: track.ID, SourceID: src.ID, SourceType: src.Type, Kind: "prewarm",
		Status: resp.StatusCode, TotalMs: res.TotalMs, ConnectMs: connectMs, TLSMs: tlsMs,
		TTFBMs: ttfbMs, Reused: reused, Bytes: int64(len(body)),
	})
	return res, nil
}

// parseTotalSize extracts the complete object size from a ranged response.
func parseTotalSize(resp *http.Response, readBytes int64) int64 {
	if cr := resp.Header.Get("Content-Range"); cr != "" {
		if i := strings.LastIndex(cr, "/"); i >= 0 {
			if n, err := strconv.ParseInt(strings.TrimSpace(cr[i+1:]), 10, 64); err == nil && n > 0 {
				return n
			}
		}
	}
	if resp.StatusCode == http.StatusOK {
		if n, err := strconv.ParseInt(resp.Header.Get("Content-Length"), 10, 64); err == nil && n > 0 {
			return n
		}
	}
	if resp.StatusCode == http.StatusPartialContent {
		// Server omitted the total size; fall back to what we have.
		return readBytes
	}
	return readBytes
}

package library

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func nowMs() int64 { return time.Now().UnixMilli() }

func joinLocal(base, rel string) string {
	return filepath.Join(base, filepath.FromSlash(rel))
}

func contextTODO() context.Context { return context.Background() }

// httpClient proxies WebDAV audio. Connections are pooled and kept alive by the
// shared transport; redirects are followed up to 5 hops (OpenList and similar
// services often redirect a file to a signed storage URL), with basic SSRF
// guards on the redirect target.
var httpClient = &http.Client{
	Transport: newHTTPTransport(),
	Timeout:   0, // streaming responses may stay open for a long time
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		if len(via) > 0 {
			orig := via[0].URL
			if !sameHostRedirectSafe(orig, req.URL) {
				return errors.New("refusing unsafe redirect")
			}
			// Never forward credentials to a different upstream host.
			if !strings.EqualFold(orig.Host, req.URL.Host) {
				req.Header.Del("Authorization")
				req.Header.Del("Proxy-Authorization")
				req.Header.Del("Cookie")
			}
		}
		return nil
	},
}

// StreamResult describes how the audio request ended (used for logging).
type StreamResult struct {
	Status int
	Bytes  int64
}

// parseByteRange parses a single "bytes=start-end" header. end is -1 when
// open-ended. Returns ok=false for unsupported multi-range or invalid values.
func parseByteRange(h string) (start, end int64, ok bool) {
	h = strings.TrimSpace(h)
	if !strings.HasPrefix(h, "bytes=") {
		return 0, 0, false
	}
	spec := strings.TrimSpace(strings.TrimPrefix(h, "bytes="))
	if strings.Contains(spec, ",") {
		return 0, 0, false
	}
	parts := strings.SplitN(spec, "-", 2)
	if len(parts) != 2 {
		return 0, 0, false
	}
	if parts[0] == "" {
		// Suffix range; do not attempt head-cache serving.
		return 0, 0, false
	}
	s, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || s < 0 {
		return 0, 0, false
	}
	if parts[1] == "" {
		return s, -1, true
	}
	e, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || e < s {
		return 0, 0, false
	}
	return s, e, true
}

// ServeStream streams a track to the browser. Local files are served with
// http.ServeContent (full Range support). WebDAV files are proxied with the
// Range header forwarded upstream; when a small head buffer was prewarmed the
// first bytes are served straight from memory, and the upstream connection is
// kept alive for the remainder.
func (s *Service) ServeStream(w http.ResponseWriter, r *http.Request, trackID int64) StreamResult {
	started := time.Now()
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return StreamResult{Status: http.StatusMethodNotAllowed}
	}
	track, err := s.GetTrack(trackID)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "track_not_found", "曲目不存在")
		return StreamResult{Status: http.StatusNotFound}
	}
	if !track.Available {
		writeJSONError(w, http.StatusGone, "track_unavailable", "曲目暂时不可用，请重新扫描曲源")
		return StreamResult{Status: http.StatusGone}
	}
	src, pw, err := s.sourceWithPassword(track.SourceID)
	if err != nil {
		if _, gerr := s.GetSource(track.SourceID); gerr != nil {
			writeJSONError(w, http.StatusNotFound, "source_missing", "曲源已被移除")
			return StreamResult{Status: http.StatusNotFound}
		}
		writeJSONError(w, http.StatusInternalServerError, "credential_error", "曲源凭据无法解密")
		return StreamResult{Status: http.StatusInternalServerError}
	}
	if !src.Enabled {
		writeJSONError(w, http.StatusServiceUnavailable, "source_disabled", "曲源已停用")
		return StreamResult{Status: http.StatusServiceUnavailable}
	}
	mime := MimeForExt(track.Ext)
	if mime == "" {
		mime = "application/octet-stream"
	}
	if src.Type == "local" {
		full, err := safeJoin(src.RootPath, track.Path)
		if err != nil {
			writeJSONError(w, http.StatusForbidden, "path_invalid", "曲目路径不合法")
			return StreamResult{Status: http.StatusForbidden}
		}
		f, err := os.Open(full)
		if err != nil {
			writeJSONError(w, http.StatusNotFound, "file_missing", "音频文件不存在或无法读取")
			return StreamResult{Status: http.StatusNotFound}
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "stat_failed", "无法读取音频文件")
			return StreamResult{Status: http.StatusInternalServerError}
		}
		w.Header().Set("Content-Type", mime)
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Cache-Control", "private, max-age=0")
		w.Header().Set("X-Accel-Buffering", "no")
		http.ServeContent(w, r, track.Filename, info.ModTime(), f)
		s.recordMetric(PlaybackMetric{
			TrackID: track.ID, SourceID: src.ID, SourceType: src.Type, Kind: "stream",
			Status: http.StatusOK, TotalMs: time.Since(started).Milliseconds(), Bytes: info.Size(),
		})
		return StreamResult{Status: http.StatusOK, Bytes: info.Size()}
	}

	s.activeStreams.Add(1)
	defer s.activeStreams.Add(-1)

	// Serve the initial range from the prewarmed head cache when available.
	if head, ok := s.getHead(track.ID); ok {
		if served, status, bytes := s.serveFromHead(w, r, head, mime, track, src, pw); served {
			return StreamResult{Status: status, Bytes: bytes}
		}
	}

	remote := joinURL(src.URL, src.RemotePath, track.Path)
	hdr := http.Header{}
	if rng := r.Header.Get("Range"); rng != "" {
		hdr.Set("Range", rng)
	}
	if ir := r.Header.Get("If-Range"); ir != "" {
		hdr.Set("If-Range", ir)
	}
	resp, tr, err := doUpstream(r.Context(), r.Method, remote, hdr, src.Username, pw)
	if err != nil {
		msg := "upstream request failed"
		if r.Context().Err() == nil {
			s.recordMetric(PlaybackMetric{TrackID: track.ID, SourceID: src.ID, SourceType: src.Type, Kind: "stream", TotalMs: time.Since(started).Milliseconds(), Error: err.Error()})
			writeJSONError(w, http.StatusBadGateway, "upstream_unreachable", "曲源连接失败，请稍后重试")
			msg = err.Error()
		}
		_ = msg
		return StreamResult{Status: http.StatusBadGateway}
	}
	defer resp.Body.Close()
	connectMs, tlsMs, ttfbMs, reused := tr.snapshot()
	record := func(status int, bytes int64, errMsg string) {
		s.recordMetric(PlaybackMetric{
			TrackID: track.ID, SourceID: src.ID, SourceType: src.Type, Kind: "stream",
			Status: status, TotalMs: time.Since(started).Milliseconds(), ConnectMs: connectMs,
			TLSMs: tlsMs, TTFBMs: ttfbMs, Reused: reused, Bytes: bytes, Error: errMsg,
		})
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		record(resp.StatusCode, 0, "upstream denied")
		writeJSONError(w, http.StatusBadGateway, "upstream_denied", "WebDAV 拒绝了访问，请检查账号权限")
		return StreamResult{Status: http.StatusBadGateway}
	}
	if resp.StatusCode == http.StatusNotFound {
		record(resp.StatusCode, 0, "remote missing")
		writeJSONError(w, http.StatusNotFound, "remote_missing", "远程音频文件不存在")
		return StreamResult{Status: http.StatusNotFound}
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		record(resp.StatusCode, 0, "upstream status")
		writeJSONError(w, http.StatusBadGateway, "upstream_error", "曲源返回异常状态")
		return StreamResult{Status: http.StatusBadGateway}
	}
	w.Header().Set("Content-Type", mime)
	if v := resp.Header.Get("Content-Length"); v != "" {
		w.Header().Set("Content-Length", v)
	}
	if v := resp.Header.Get("Content-Range"); v != "" {
		w.Header().Set("Content-Range", v)
	}
	if v := resp.Header.Get("Accept-Ranges"); v != "" {
		w.Header().Set("Accept-Ranges", v)
	} else {
		w.Header().Set("Accept-Ranges", "none")
	}
	if v := resp.Header.Get("ETag"); v != "" {
		w.Header().Set("ETag", v)
	}
	if v := resp.Header.Get("Last-Modified"); v != "" {
		w.Header().Set("Last-Modified", v)
	}
	w.Header().Set("Cache-Control", "private, max-age=0")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(resp.StatusCode)
	if fl, ok := w.(http.Flusher); ok {
		fl.Flush()
	}
	if r.Method == http.MethodHead {
		record(resp.StatusCode, 0, "")
		return StreamResult{Status: resp.StatusCode}
	}
	n, cerr := copyWithFlush(w, resp.Body)
	errMsg := ""
	if cerr != nil && r.Context().Err() == nil && !errors.Is(cerr, context.Canceled) {
		errMsg = cerr.Error()
	}
	record(resp.StatusCode, n, errMsg)
	return StreamResult{Status: resp.StatusCode, Bytes: n}
}

// serveFromHead answers a request from the in-memory head cache when the
// requested range starts inside the cached bytes (typically byte 0, but Chrome
// may request sub-ranges after partially buffering a prefetched track). When
// the requested range extends past the cached head, the upstream continuation
// is validated *before* response headers are committed so a misbehaving or
// non-Range upstream can never truncate a 206 response at the 256 KB boundary.
func (s *Service) serveFromHead(w http.ResponseWriter, r *http.Request, head *headEntry, mime string, track TrackRow, src Source, pw string) (bool, int, int64) {
	if head == nil || head.total <= 0 || len(head.data) == 0 {
		return false, 0, 0
	}
	headLen := int64(len(head.data))
	if headLen > head.total {
		headLen = head.total
	}
	rng := r.Header.Get("Range")
	var start, end int64
	partial := false
	if rng == "" {
		// Only answer a non-ranged request from cache when the whole file is
		// cached; otherwise fall back to a normal upstream 200 response.
		if !head.complete || headLen < head.total {
			return false, 0, 0
		}
		start, end = 0, head.total-1
	} else {
		var ok bool
		start, end, ok = parseByteRange(rng)
		if !ok || start < 0 || start >= headLen {
			return false, 0, 0
		}
		if end < 0 || end >= head.total {
			end = head.total - 1
		}
		if end < start {
			return false, 0, 0
		}
		partial = true
	}
	started := time.Now()
	length := end - start + 1

	writeCommonHeaders := func() {
		w.Header().Set("Content-Type", mime)
		w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
		if partial {
			w.Header().Set("Content-Range", "bytes "+strconv.FormatInt(start, 10)+"-"+strconv.FormatInt(end, 10)+"/"+strconv.FormatInt(head.total, 10))
		}
		w.Header().Set("Accept-Ranges", "bytes")
		if head.etag != "" {
			w.Header().Set("ETag", head.etag)
		}
		w.Header().Set("Cache-Control", "private, max-age=0")
		w.Header().Set("X-Accel-Buffering", "no")
	}

	// Entire requested range fits in the cached head.
	if end+1 <= headLen {
		body := head.data[start : end+1]
		writeCommonHeaders()
		status := http.StatusOK
		if partial {
			status = http.StatusPartialContent
		}
		w.WriteHeader(status)
		var n int64
		if r.Method != http.MethodHead {
			m, _ := w.Write(body)
			n = int64(m)
		}
		s.recordMetric(PlaybackMetric{
			TrackID: track.ID, SourceID: src.ID, SourceType: src.Type, Kind: "stream",
			Status: status, TotalMs: time.Since(started).Milliseconds(),
			TTFBMs: 0, Reused: true, HeadCacheHit: true, Bytes: n,
		})
		return true, status, n
	}

	// Cached head covers only the first part. Validate the upstream
	// continuation first; if it fails, return false so the caller performs a
	// clean full-range upstream request instead of truncating this response.
	remote := joinURL(src.URL, src.RemotePath, track.Path)
	hdr := http.Header{}
	hdr.Set("Range", "bytes="+strconv.FormatInt(headLen, 10)+"-"+strconv.FormatInt(end, 10))
	resp, tr, err := doUpstream(r.Context(), http.MethodGet, remote, hdr, src.Username, pw)
	if err != nil {
		return false, 0, 0
	}
	if resp.StatusCode != http.StatusPartialContent {
		resp.Body.Close()
		return false, 0, 0
	}
	wantPrefix := "bytes " + strconv.FormatInt(headLen, 10) + "-"
	if cr := resp.Header.Get("Content-Range"); !strings.HasPrefix(cr, wantPrefix) {
		resp.Body.Close()
		return false, 0, 0
	}
	defer resp.Body.Close()
	connectMs, tlsMs, ttfbMs, reused := tr.snapshot()

	writeCommonHeaders()
	w.WriteHeader(http.StatusPartialContent)
	if r.Method == http.MethodHead {
		s.recordMetric(PlaybackMetric{
			TrackID: track.ID, SourceID: src.ID, SourceType: src.Type, Kind: "stream",
			Status: http.StatusPartialContent, TotalMs: time.Since(started).Milliseconds(),
			ConnectMs: connectMs, TLSMs: tlsMs, TTFBMs: ttfbMs, Reused: reused,
			HeadCacheHit: true,
		})
		return true, http.StatusPartialContent, 0
	}
	written, werr := w.Write(head.data[start:headLen])
	if fl, ok := w.(http.Flusher); ok {
		fl.Flush()
	}
	totalWritten := int64(written)
	if werr != nil || r.Context().Err() != nil {
		s.recordMetric(PlaybackMetric{
			TrackID: track.ID, SourceID: src.ID, SourceType: src.Type, Kind: "stream",
			Status: http.StatusPartialContent, TotalMs: time.Since(started).Milliseconds(),
			Reused: true, HeadCacheHit: true, Bytes: totalWritten,
		})
		return true, http.StatusPartialContent, totalWritten
	}
	remaining := length - (headLen - start)
	n, _ := copyNWithFlush(w, resp.Body, remaining)
	s.recordMetric(PlaybackMetric{
		TrackID: track.ID, SourceID: src.ID, SourceType: src.Type, Kind: "stream",
		Status: http.StatusPartialContent, TotalMs: time.Since(started).Milliseconds(),
		ConnectMs: connectMs, TLSMs: tlsMs, TTFBMs: ttfbMs, Reused: reused,
		HeadCacheHit: true, Bytes: totalWritten + n,
	})
	return true, http.StatusPartialContent, totalWritten + n
}

func writeJSONError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(`{"error":{"code":"` + code + `","message":"` + message + `"}}`))
}

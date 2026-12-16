package library

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func nowMs() int64 { return time.Now().UnixMilli() }

func joinLocal(base, rel string) string {
	return filepath.Join(base, filepath.FromSlash(rel))
}

func contextTODO() context.Context { return context.Background() }

// httpClient proxies WebDAV audio. Redirects are only followed when they stay
// on the same host, so a misbehaving remote cannot bounce requests to
// arbitrary internal services.
var httpClient = &http.Client{
	Transport: newHTTPTransport(),
	Timeout:   0, // streaming responses may stay open for a long time
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			return errors.New("too many redirects")
		}
		if len(via) > 0 && !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
			return errors.New("refusing cross-host redirect")
		}
		return nil
	},
}

// StreamResult describes how the audio request ended (used for logging).
type StreamResult struct {
	Status int
	Bytes  int64
}

// ServeStream streams a track to the browser. Local files are served with
// http.ServeContent (full Range support). WebDAV files are proxied with the
// Range header forwarded upstream; if the upstream ignores Range and replies
// 200, that status is passed through unchanged instead of faking a 206.
func (s *Service) ServeStream(w http.ResponseWriter, r *http.Request, trackID int64) StreamResult {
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
	src, err := s.GetSource(track.SourceID)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "source_missing", "曲源已被移除")
		return StreamResult{Status: http.StatusNotFound}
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
		http.ServeContent(w, r, track.Filename, info.ModTime(), f)
		return StreamResult{Status: http.StatusOK, Bytes: info.Size()}
	}
	// WebDAV proxy
	pw, err := s.SourcePassword(src)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "credential_error", "曲源凭据无法解密")
		return StreamResult{Status: http.StatusInternalServerError}
	}
	remote := joinURL(src.URL, src.RemotePath, track.Path)
	req, err := http.NewRequestWithContext(r.Context(), r.Method, remote, nil)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "request_error", "无法构建远程请求")
		return StreamResult{Status: http.StatusInternalServerError}
	}
	if src.Username != "" || pw != "" {
		req.SetBasicAuth(src.Username, pw)
	}
	if rng := r.Header.Get("Range"); rng != "" {
		req.Header.Set("Range", rng)
	}
	if ir := r.Header.Get("If-Range"); ir != "" {
		req.Header.Set("If-Range", ir)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, "upstream_unreachable", "曲源连接失败，请稍后重试")
		return StreamResult{Status: http.StatusBadGateway}
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		writeJSONError(w, http.StatusBadGateway, "upstream_denied", "WebDAV 拒绝了访问，请检查账号权限")
		return StreamResult{Status: http.StatusBadGateway}
	}
	if resp.StatusCode == http.StatusNotFound {
		writeJSONError(w, http.StatusNotFound, "remote_missing", "远程音频文件不存在")
		return StreamResult{Status: http.StatusNotFound}
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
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
	w.WriteHeader(resp.StatusCode)
	if r.Method == http.MethodHead {
		return StreamResult{Status: resp.StatusCode}
	}
	n, _ := copyWithFlush(w, resp.Body)
	return StreamResult{Status: resp.StatusCode, Bytes: n}
}

func writeJSONError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(`{"error":{"code":"` + code + `","message":"` + message + `"}}`))
}

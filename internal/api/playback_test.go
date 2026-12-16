package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPrewarmPlaybackDiagnosticsAndSettings(t *testing.T) {
	requireTool(t, "ffprobe")
	e := newTestEnv(t)
	admin := e.adminSession()
	_, localIDs := e.setupLocalLibrary(admin, 1)
	if len(localIDs) != 1 {
		t.Fatalf("local tracks = %v", localIDs)
	}

	// Local prewarm is a cheap no-op.
	code, out, _ := admin.do(http.MethodGet, "/api/tracks/"+localIDs[0]+"/prewarm?quality=auto", nil)
	if code != http.StatusOK || out["mode"] != "local" || out["skipped"] == true {
		t.Fatalf("local prewarm = %d %v", code, out)
	}
	// Tracks that need transcoding are skipped instead of starting FFmpeg.
	code, out, _ = admin.do(http.MethodGet, "/api/tracks/"+localIDs[0]+"/prewarm?quality=compatible", nil)
	if code != http.StatusOK || out["skipped"] != true || out["reason"] != "transcode" {
		t.Fatalf("transcode prewarm should be skipped: %d %v", code, out)
	}

	// WebDAV source.
	davRoot := filepath.Join(t.TempDir(), "dav")
	wavPath := filepath.Join(davRoot, "AlbumB", "01-dav.wav")
	writeWAV(t, wavPath, 1)
	dav := newFakeDAV(t, davRoot, "davuser", "davpass")
	defer dav.Close()
	code, out, _ = admin.do(http.MethodPost, "/api/admin/sources", map[string]any{
		"name": "DAV", "type": "webdav", "url": dav.URL, "username": "davuser", "password": "davpass",
		"remotePath": "/", "enabled": true, "allowCache": true, "allowTranscode": true, "scanInterval": 0,
	})
	if code != http.StatusCreated {
		t.Fatalf("create dav source = %d %v", code, out)
	}
	srcID := int64(out["id"].(float64))
	if code, _, _ := admin.do(http.MethodPost, fmt.Sprintf("/api/admin/sources/%d/scan", srcID), nil); code != http.StatusOK {
		t.Fatal("dav scan start failed")
	}
	waitScan(t, admin, srcID)
	_, tracksOut, _ := admin.do(http.MethodGet, "/api/admin/tracks?limit=100", nil)
	var davTrackID string
	for _, it := range tracksOut["items"].([]any) {
		m := it.(map[string]any)
		if m["source"] == "webdav" {
			davTrackID = m["id"].(string)
		}
	}
	if davTrackID == "" {
		t.Fatal("no webdav track found")
	}

	// Prewarm fetches only a small head chunk and caches it.
	code, out, _ = admin.do(http.MethodGet, "/api/tracks/"+davTrackID+"/prewarm?quality=auto", nil)
	if code != http.StatusOK || out["mode"] != "webdav" {
		t.Fatalf("prewarm = %d %v", code, out)
	}
	if int(out["bytes"].(float64)) == 0 || int(out["totalBytes"].(float64)) == 0 {
		t.Fatalf("prewarm bytes = %v", out)
	}
	code, out, _ = admin.do(http.MethodGet, "/api/tracks/"+davTrackID+"/prewarm?quality=auto", nil)
	if code != http.StatusOK || out["cached"] != true {
		t.Fatalf("second prewarm should hit cache: %d %v", code, out)
	}

	// Streaming the first range should be answered from the head cache.
	rawFile, err := os.ReadFile(wavPath)
	if err != nil {
		t.Fatal(err)
	}
	resp, body := admin.raw(http.MethodGet, "/api/tracks/"+davTrackID+"/stream", map[string]string{"Range": "bytes=0-99"})
	if resp.StatusCode != http.StatusPartialContent || len(body) != 100 {
		t.Fatalf("cached range stream = %d %d bytes", resp.StatusCode, len(body))
	}
	if !bytes.Equal(body, rawFile[:100]) {
		t.Fatal("cached range bytes mismatch")
	}
	if cr := resp.Header.Get("Content-Range"); cr != fmt.Sprintf("bytes 0-99/%d", len(rawFile)) {
		t.Errorf("Content-Range = %q", cr)
	}

	// Diagnostics expose upstream metrics and head cache state.
	code, diag, _ := admin.do(http.MethodGet, "/api/admin/diagnostics", nil)
	if code != http.StatusOK {
		t.Fatalf("diagnostics = %d", code)
	}
	pb, _ := diag["playback"].(map[string]any)
	up, _ := pb["upstream"].(map[string]any)
	if up == nil || int(up["headCacheItems"].(float64)) < 1 {
		t.Fatalf("upstream stats = %v", pb)
	}
	if recent, _ := up["recent"].([]any); len(recent) == 0 {
		t.Fatalf("upstream recent metrics empty: %v", up)
	}

	// Client timing report feeds the diagnostics summary.
	code, _, _ = admin.do(http.MethodPost, "/api/playback/report", map[string]any{
		"trackId": davTrackID, "title": "测试歌曲", "source": "webdav", "ext": "wav", "quality": "auto",
		"prefetched": true, "prefetchState": "ready", "clickToPlayMs": 420, "metadataMs": 300, "canplayMs": 350, "bufferMs": 80,
	})
	if code != http.StatusOK {
		t.Fatalf("playback report = %d", code)
	}
	_, diag, _ = admin.do(http.MethodGet, "/api/admin/diagnostics", nil)
	cl := diag["playback"].(map[string]any)["client"].(map[string]any)
	if int(cl["count"].(float64)) != 1 || cl["lastPrefetch"] != "ready" {
		t.Fatalf("client summary = %v", cl)
	}
	if avg := cl["avgClickMs"].(float64); avg < 419 || avg > 421 {
		t.Errorf("avgClickMs = %v", avg)
	}
	// Failure reports surface the most recent failure reason.
	code, _, _ = admin.do(http.MethodPost, "/api/playback/report", map[string]any{
		"trackId": davTrackID, "source": "webdav", "ext": "wav", "failed": true, "failure": "network: 模拟失败",
	})
	if code != http.StatusOK {
		t.Fatalf("failed report = %d", code)
	}
	_, diag, _ = admin.do(http.MethodGet, "/api/admin/diagnostics", nil)
	cl = diag["playback"].(map[string]any)["client"].(map[string]any)
	lf, _ := cl["lastFailure"].(map[string]any)
	if lf == nil || !strings.Contains(fmt.Sprint(lf["failure"]), "模拟失败") {
		t.Errorf("lastFailure = %v", cl["lastFailure"])
	}

	// Settings: prefetch toggle defaults on, partial update keeps it, explicit false disables.
	code, st, _ := admin.do(http.MethodGet, "/api/admin/settings", nil)
	if code != http.StatusOK || st["prefetchEnabled"] != true {
		t.Fatalf("default prefetchEnabled = %v", st["prefetchEnabled"])
	}
	payload := map[string]any{
		"siteName": "测试站", "siteDescription": "d", "defaultTheme": "system", "defaultQuality": "auto",
		"guestAccess": false, "registrationEnabled": false, "scanIntervalMinutes": 0,
		"transcodeBitrate": "192k", "transcodeConcurrency": 1, "cacheLimitMB": 256,
		"backupIntervalHours": 0, "backupKeep": 10,
	}
	if code, _, _ := admin.do(http.MethodPut, "/api/admin/settings", payload); code != http.StatusOK {
		t.Fatalf("save settings = %d", code)
	}
	_, st, _ = admin.do(http.MethodGet, "/api/admin/settings", nil)
	if st["prefetchEnabled"] != true {
		t.Errorf("omitting prefetchEnabled should keep current value, got %v", st["prefetchEnabled"])
	}
	payload["prefetchEnabled"] = false
	if code, _, _ := admin.do(http.MethodPut, "/api/admin/settings", payload); code != http.StatusOK {
		t.Fatalf("save settings false = %d", code)
	}
	_, pub, _ := admin.do(http.MethodGet, "/api/public/site", nil)
	if pub["settings"].(map[string]any)["prefetchEnabled"] != false {
		t.Errorf("public prefetchEnabled should be false: %v", pub)
	}
}

func TestWebDAVRedirectCompatibility(t *testing.T) {
	requireTool(t, "ffprobe")
	e := newTestEnv(t)
	admin := e.adminSession()
	davRoot := filepath.Join(t.TempDir(), "dav")
	wavPath := filepath.Join(davRoot, "AlbumC", "01-redir.wav")
	writeWAV(t, wavPath, 1)
	dav := newFakeDAV(t, davRoot, "u", "p")
	defer dav.Close()
	// Public signed storage host (no WebDAV credentials required), mirroring
	// OpenList/AList style redirects to object storage.
	storage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		full := filepath.Join(davRoot, filepath.FromSlash(strings.TrimPrefix(r.URL.Path, "/")))
		if !strings.HasPrefix(full, davRoot) {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, full)
	}))
	defer storage.Close()
	target, _ := url.Parse(dav.URL)
	proxy := httputil.NewSingleHostReverseProxy(target)
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			http.Redirect(w, r, storage.URL+r.URL.RequestURI(), http.StatusFound)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	defer redirector.Close()

	code, out, _ := admin.do(http.MethodPost, "/api/admin/sources", map[string]any{
		"name": "OpenList", "type": "webdav", "url": redirector.URL, "username": "u", "password": "p",
		"remotePath": "/", "enabled": true, "allowCache": true, "allowTranscode": true, "scanInterval": 0,
	})
	if code != http.StatusCreated {
		t.Fatalf("create redirect source = %d %v", code, out)
	}
	srcID := int64(out["id"].(float64))
	if code, _, _ := admin.do(http.MethodPost, fmt.Sprintf("/api/admin/sources/%d/scan", srcID), nil); code != http.StatusOK {
		t.Fatal("scan start failed")
	}
	waitScan(t, admin, srcID)
	_, tracksOut, _ := admin.do(http.MethodGet, "/api/admin/tracks?limit=100", nil)
	var tid string
	for _, it := range tracksOut["items"].([]any) {
		m := it.(map[string]any)
		if m["sourceName"] == "OpenList" {
			tid = m["id"].(string)
		}
	}
	if tid == "" {
		t.Fatal("redirect source track not found")
	}
	rawFile, _ := os.ReadFile(wavPath)
	resp, body := admin.raw(http.MethodGet, "/api/tracks/"+tid+"/stream", map[string]string{"Range": "bytes=100-299"})
	if resp.StatusCode != http.StatusPartialContent || len(body) != 200 {
		t.Fatalf("redirected stream = %d %d bytes", resp.StatusCode, len(body))
	}
	if !bytes.Equal(body, rawFile[100:300]) {
		t.Fatal("redirected stream bytes mismatch")
	}
	code, pre, _ := admin.do(http.MethodGet, "/api/tracks/"+tid+"/prewarm?quality=auto", nil)
	if code != http.StatusOK || int(pre["bytes"].(float64)) == 0 {
		t.Fatalf("redirected prewarm = %d %v", code, pre)
	}
}

func TestPlaybackReportRequiresAuth(t *testing.T) {
	e := newTestEnv(t)
	s := e.session()
	req, _ := http.NewRequest(http.MethodPost, e.ts.URL+"/api/playback/report", bytes.NewReader([]byte(`{"trackId":"1"}`)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-YM-CSRF", "1")
	resp, err := s.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated report = %d, want 401", resp.StatusCode)
	}
	var body map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&body)
	if body["error"] == nil {
		t.Fatalf("expected error body, got %v", body)
	}
}

/* ================= 播放稳定性专项 ================= */

func TestWebDAVStreamBeyondHeadCacheAndRange(t *testing.T) {
	requireTool(t, "ffprobe")
	e := newTestEnv(t)
	admin := e.adminSession()
	davRoot := filepath.Join(t.TempDir(), "dav")
	wavPath := filepath.Join(davRoot, "AlbumS", "long.wav")
	writeWAV(t, wavPath, 20) // ~320 KB > 256 KB head cache
	raw, err := os.ReadFile(wavPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) <= 256*1024 {
		t.Fatalf("fixture too small: %d", len(raw))
	}
	dav := newFakeDAV(t, davRoot, "u", "p")
	defer dav.Close()
	code, out, _ := admin.do(http.MethodPost, "/api/admin/sources", map[string]any{
		"name": "LongDAV", "type": "webdav", "url": dav.URL, "username": "u", "password": "p",
		"remotePath": "/", "enabled": true, "allowCache": true, "allowTranscode": true, "scanInterval": 0,
	})
	if code != http.StatusCreated {
		t.Fatalf("create source = %d %v", code, out)
	}
	srcID := int64(out["id"].(float64))
	if code, _, _ := admin.do(http.MethodPost, fmt.Sprintf("/api/admin/sources/%d/scan", srcID), nil); code != http.StatusOK {
		t.Fatal("scan start failed")
	}
	if latest := waitScan(t, admin, srcID); latest["status"] != "done" {
		t.Fatalf("scan failed: %v", latest)
	}
	tid := trackByPath(t, admin, "long.wav")
	code, pre, _ := admin.do(http.MethodGet, "/api/tracks/"+tid+"/prewarm?quality=auto", nil)
	if code != http.StatusOK {
		t.Fatalf("prewarm = %d %v", code, pre)
	}
	if int(pre["bytes"].(float64)) != 256*1024 || int(pre["totalBytes"].(float64)) != len(raw) {
		t.Fatalf("prewarm head = %v, want 262144/%d", pre, len(raw))
	}
	// Full open-ended range must cross the head-cache boundary without truncation.
	resp, body := admin.raw(http.MethodGet, "/api/tracks/"+tid+"/stream", map[string]string{"Range": "bytes=0-"})
	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("full range status = %d, want 206", resp.StatusCode)
	}
	if len(body) != len(raw) || !bytes.Equal(body, raw) {
		t.Fatalf("full range bytes = %d, want %d (equal=%v)", len(body), len(raw), bytes.Equal(body, raw))
	}
	if cr := resp.Header.Get("Content-Range"); cr != fmt.Sprintf("bytes 0-%d/%d", len(raw)-1, len(raw)) {
		t.Errorf("Content-Range = %q", cr)
	}
	// Range starting inside the head and ending beyond it.
	resp, body = admin.raw(http.MethodGet, "/api/tracks/"+tid+"/stream", map[string]string{"Range": "bytes=100000-300000"})
	if resp.StatusCode != http.StatusPartialContent || len(body) != 200001 || !bytes.Equal(body, raw[100000:300001]) {
		t.Fatalf("cross-boundary range = %d, %d bytes", resp.StatusCode, len(body))
	}
	// A second track prewarm must not disturb the current track stream.
	_, body = admin.raw(http.MethodGet, "/api/tracks/"+tid+"/stream", map[string]string{"Range": "bytes=0-1023"})
	if len(body) != 1024 || !bytes.Equal(body, raw[:1024]) {
		t.Fatalf("sub-range after prewarm = %d bytes", len(body))
	}
}

func TestWebDAVUpstreamIgnoringRangeFallback(t *testing.T) {
	requireTool(t, "ffprobe")
	e := newTestEnv(t)
	admin := e.adminSession()
	raw := make([]byte, 300*1024)
	for i := range raw {
		raw[i] = byte(i % 251)
	}
	// Minimal WebDAV server that always answers GET with 200 and the full body,
	// ignoring Range (some simple/older WebDAV implementations behave this way).
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != "u" || p != "p" {
			w.Header().Set("WWW-Authenticate", `Basic realm="dav"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Method == "PROPFIND" {
			var b strings.Builder
			b.WriteString(`<?xml version="1.0"?><d:multistatus xmlns:d="DAV:">`)
			write := func(href string, dir bool, size int) {
				b.WriteString("<d:response><d:href>" + href + "</d:href><d:propstat><d:prop>")
				if dir {
					b.WriteString("<d:resourcetype><d:collection/></d:resourcetype>")
				} else {
					b.WriteString(fmt.Sprintf("<d:resourcetype/><d:getcontentlength>%d</d:getcontentlength><d:getetag>\"1\"</d:getetag>", size))
				}
				b.WriteString("<d:getlastmodified>Wed, 01 Jan 2025 00:00:00 GMT</d:getlastmodified></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>")
			}
			write("/", true, 0)
			if r.Header.Get("Depth") != "0" {
				write("/range.wav", false, len(raw))
			}
			b.WriteString("</d:multistatus>")
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(207)
			_, _ = w.Write([]byte(b.String()))
			return
		}
		// Deliberately ignore Range and always send 200 + full body.
		w.Header().Set("Content-Type", "audio/wav")
		w.Header().Set("Content-Length", fmt.Sprint(len(raw)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
	}))
	defer srv.Close()
	// Use a real WAV so ffprobe can probe metadata.
	wavPath := filepath.Join(t.TempDir(), "range.wav")
	writeWAV(t, wavPath, 20)
	wavRaw, _ := os.ReadFile(wavPath)
	_ = wavRaw
	// Replace raw with a valid WAV of the same >256KB size.
	raw = wavRaw
	// Recreate server with actual WAV length is not necessary: handler closure
	// reads `raw` at request time, so updating raw above is visible.
	code, out, _ := admin.do(http.MethodPost, "/api/admin/sources", map[string]any{
		"name": "NoRangeDAV", "type": "webdav", "url": srv.URL, "username": "u", "password": "p",
		"remotePath": "/", "enabled": true, "allowCache": true, "allowTranscode": true, "scanInterval": 0,
	})
	if code != http.StatusCreated {
		t.Fatalf("create source = %d %v", code, out)
	}
	srcID := int64(out["id"].(float64))
	if code, _, _ := admin.do(http.MethodPost, fmt.Sprintf("/api/admin/sources/%d/scan", srcID), nil); code != http.StatusOK {
		t.Fatal("scan start failed")
	}
	if latest := waitScan(t, admin, srcID); latest["status"] != "done" {
		t.Fatalf("scan failed: %v", latest)
	}
	tid := trackByPath(t, admin, "range.wav")
	code, pre, _ := admin.do(http.MethodGet, "/api/tracks/"+tid+"/prewarm?quality=auto", nil)
	if code != http.StatusOK {
		t.Fatalf("prewarm = %d %v", code, pre)
	}
	if int(pre["totalBytes"].(float64)) != 0 {
		t.Fatalf("upstream ignoring Range must not create partial head cache: %v", pre)
	}
	resp, body := admin.raw(http.MethodGet, "/api/tracks/"+tid+"/stream", map[string]string{"Range": "bytes=0-"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("fallback stream status = %d, want 200", resp.StatusCode)
	}
	if len(body) != len(raw) || !bytes.Equal(body, raw) {
		t.Fatalf("fallback body = %d bytes, want %d", len(body), len(raw))
	}
}

func TestRedirectStripsAuthorizationOnCrossHost(t *testing.T) {
	requireTool(t, "ffprobe")
	e := newTestEnv(t)
	admin := e.adminSession()
	davRoot := filepath.Join(t.TempDir(), "dav")
	wavPath := filepath.Join(davRoot, "AlbumR", "redir.wav")
	writeWAV(t, wavPath, 1)
	raw, _ := os.ReadFile(wavPath)
	dav := newFakeDAV(t, davRoot, "u", "p")
	defer dav.Close()
	authSeen := make(chan string, 4)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case authSeen <- r.Header.Get("Authorization"):
		default:
		}
		http.ServeContent(w, r, "redir.wav", time.Time{}, bytes.NewReader(raw))
	}))
	defer target.Close()
	originURL, _ := url.Parse(dav.URL)
	proxy := httputil.NewSingleHostReverseProxy(originURL)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			http.Redirect(w, r, target.URL+"/signed/redir.wav", http.StatusFound)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	defer origin.Close()
	code, out, _ := admin.do(http.MethodPost, "/api/admin/sources", map[string]any{
		"name": "RedirectAuth", "type": "webdav", "url": origin.URL, "username": "u", "password": "p",
		"remotePath": "/", "enabled": true, "allowCache": true, "allowTranscode": true, "scanInterval": 0,
	})
	if code != http.StatusCreated {
		t.Fatalf("create source = %d %v", code, out)
	}
	srcID := int64(out["id"].(float64))
	if code, _, _ := admin.do(http.MethodPost, fmt.Sprintf("/api/admin/sources/%d/scan", srcID), nil); code != http.StatusOK {
		t.Fatal("scan start failed")
	}
	if latest := waitScan(t, admin, srcID); latest["status"] != "done" {
		t.Fatalf("scan failed: %v", latest)
	}
	tid := trackByPath(t, admin, "redir.wav")
	resp, body := admin.raw(http.MethodGet, "/api/tracks/"+tid+"/stream", map[string]string{"Range": "bytes=100-299"})
	if resp.StatusCode != http.StatusPartialContent || len(body) != 200 || !bytes.Equal(body, raw[100:300]) {
		t.Fatalf("redirected stream = %d, %d bytes", resp.StatusCode, len(body))
	}
	select {
	case got := <-authSeen:
		if got != "" {
			t.Fatalf("Authorization leaked to redirect target: %q", got)
		}
	default:
		// The request may have been served by the target before channel read;
		// drain one more time.
		select {
		case got := <-authSeen:
			if got != "" {
				t.Fatalf("Authorization leaked to redirect target: %q", got)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("redirect target was never contacted")
		}
	}
}

func TestSlowWebDAVStreamCompletesWithoutFixedTimeout(t *testing.T) {
	requireTool(t, "ffprobe")
	e := newTestEnv(t)
	admin := e.adminSession()
	davRoot := filepath.Join(t.TempDir(), "dav")
	wavPath := filepath.Join(davRoot, "AlbumT", "slow.wav")
	writeWAV(t, wavPath, 1)
	raw, _ := os.ReadFile(wavPath)
	// Wrap the normal DAV handler: ffprobe (Lavf user agent) gets fast file
	// access, while our streaming client (YuMusic user agent) receives the body
	// slowly in chunks to verify there is no short fixed connection timeout.
	base := newFakeDAV(t, davRoot, "u", "p")
	defer base.Close()
	baseURL, _ := url.Parse(base.URL)
	proxy := httputil.NewSingleHostReverseProxy(baseURL)
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && strings.HasPrefix(r.Header.Get("User-Agent"), "YuMusic/") {
			if u, p, ok := r.BasicAuth(); !ok || u != "u" || p != "p" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "audio/wav")
			w.Header().Set("Content-Length", fmt.Sprint(len(raw)))
			w.WriteHeader(http.StatusOK)
			fl, _ := w.(http.Flusher)
			chunk := 1024
			for off := 0; off < len(raw); off += chunk {
				end := off + chunk
				if end > len(raw) {
					end = len(raw)
				}
				if _, err := w.Write(raw[off:end]); err != nil {
					return
				}
				if fl != nil {
					fl.Flush()
				}
				time.Sleep(80 * time.Millisecond)
			}
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	defer slow.Close()
	code, out, _ := admin.do(http.MethodPost, "/api/admin/sources", map[string]any{
		"name": "SlowDAV", "type": "webdav", "url": slow.URL, "username": "u", "password": "p",
		"remotePath": "/", "enabled": true, "allowCache": true, "allowTranscode": true, "scanInterval": 0,
	})
	if code != http.StatusCreated {
		t.Fatalf("create source = %d %v", code, out)
	}
	srcID := int64(out["id"].(float64))
	if code, _, _ := admin.do(http.MethodPost, fmt.Sprintf("/api/admin/sources/%d/scan", srcID), nil); code != http.StatusOK {
		t.Fatal("scan start failed")
	}
	if latest := waitScan(t, admin, srcID); latest["status"] != "done" {
		t.Fatalf("scan failed: %v", latest)
	}
	tid := trackByPath(t, admin, "slow.wav")
	start := time.Now()
	resp, body := admin.raw(http.MethodGet, "/api/tracks/"+tid+"/stream", nil)
	elapsed := time.Since(start)
	if resp.StatusCode != http.StatusOK || len(body) != len(raw) || !bytes.Equal(body, raw) {
		t.Fatalf("slow stream = %d, %d/%d bytes", resp.StatusCode, len(body), len(raw))
	}
	if elapsed < 700*time.Millisecond {
		t.Fatalf("slow stream finished too quickly (%v); test did not exercise slow transfer", elapsed)
	}
}

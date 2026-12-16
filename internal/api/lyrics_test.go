package api

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func genAudioAPI(t *testing.T, path string, args ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	base := []string{"-v", "error", "-y", "-f", "lavfi", "-i", "sine=frequency=440:duration=0.25"}
	base = append(base, args...)
	base = append(base, path)
	cmd := exec.Command("ffmpeg", base...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg %v: %v\n%s", args, err, out)
	}
}

func trackByPath(t *testing.T, admin *session, suffix string) string {
	t.Helper()
	_, out, _ := admin.do(http.MethodGet, "/api/admin/tracks?limit=200", nil)
	items, _ := out["items"].([]any)
	for _, it := range items {
		m := it.(map[string]any)
		if strings.HasSuffix(fmt.Sprint(m["path"]), suffix) {
			return m["id"].(string)
		}
	}
	t.Fatalf("track ending with %q not found", suffix)
	return ""
}

func TestEmbeddedLyricsScanAndReextract(t *testing.T) {
	requireTool(t, "ffmpeg", "ffprobe")
	e := newTestEnv(t)
	admin := e.adminSession()
	music := filepath.Join(e.musicDir, "AlbumL")
	genAudioAPI(t, filepath.Join(music, "01-embed.flac"), "-codec:a", "flac", "-metadata", "lyrics=[00:00.00]FLAC 内嵌歌词")
	genAudioAPI(t, filepath.Join(music, "02-sidecar.flac"), "-codec:a", "flac", "-metadata", "lyrics=FLAC 被同名歌词覆盖")
	if err := os.WriteFile(filepath.Join(music, "02-sidecar.lrc"), []byte("[00:00.00]同名 LRC 优先\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	genAudioAPI(t, filepath.Join(music, "03-mp3.mp3"), "-codec:a", "libmp3lame", "-q:a", "9", "-metadata", "lyrics=MP3 内嵌歌词")
	genAudioAPI(t, filepath.Join(music, "04-old.flac"), "-codec:a", "flac") // no lyrics at scan time

	code, out, _ := admin.do(http.MethodPost, "/api/admin/sources", map[string]any{
		"name": "本地歌词", "type": "local", "rootPath": e.musicDir,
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

	embedID := trackByPath(t, admin, "01-embed.flac")
	sidecarID := trackByPath(t, admin, "02-sidecar.flac")
	mp3ID := trackByPath(t, admin, "03-mp3.mp3")
	oldID := trackByPath(t, admin, "04-old.flac")

	// FLAC and MP3 embedded lyrics are extracted during scan.
	for _, tc := range []struct{ id, want string }{
		{embedID, "FLAC 内嵌歌词"},
		{mp3ID, "MP3 内嵌歌词"},
	} {
		code, lyr, _ := admin.do(http.MethodGet, "/api/tracks/"+tc.id+"/lyrics", nil)
		if code != http.StatusOK || lyr["source"] != "embedded" || !strings.Contains(fmt.Sprint(lyr["content"]), tc.want) {
			t.Errorf("track %s lyrics = %d %v", tc.id, code, lyr)
		}
	}
	// Sidecar .lrc keeps priority over embedded lyrics.
	code, lyr, _ := admin.do(http.MethodGet, "/api/tracks/"+sidecarID+"/lyrics", nil)
	if code != http.StatusOK || lyr["source"] != "file" || !strings.Contains(fmt.Sprint(lyr["content"]), "同名 LRC 优先") {
		t.Errorf("sidecar priority lyrics = %d %v", code, lyr)
	}
	// Manual edit keeps highest priority.
	code, _, _ = admin.do(http.MethodPut, "/api/tracks/"+sidecarID+"/lyrics", map[string]any{"content": "[00:00.00]手动歌词"})
	if code != http.StatusOK {
		t.Fatalf("save manual lyrics = %d", code)
	}
	_, lyr, _ = admin.do(http.MethodGet, "/api/tracks/"+sidecarID+"/lyrics", nil)
	if lyr["source"] != "manual" || !strings.Contains(fmt.Sprint(lyr["content"]), "手动歌词") {
		t.Errorf("manual priority lyrics = %v", lyr)
	}
	// Old track has no embedded lyrics initially.
	_, lyr, _ = admin.do(http.MethodGet, "/api/tracks/"+oldID+"/lyrics", nil)
	if lyr["source"] != "none" {
		t.Errorf("old track lyrics = %v, want none", lyr)
	}

	// Replace the audio file with one containing lyrics and re-extract for a
	// single existing track without rescanning.
	genAudioAPI(t, filepath.Join(music, "04-old.flac"), "-codec:a", "flac", "-metadata", "lyrics=后来写入的内嵌歌词")
	code, res, _ := admin.do(http.MethodPost, "/api/admin/tracks/"+oldID+"/lyrics/extract", nil)
	if code != http.StatusOK || res["ok"] != true || int(res["embeddedLength"].(float64)) == 0 {
		t.Fatalf("single extract = %d %v", code, res)
	}
	_, lyr, _ = admin.do(http.MethodGet, "/api/tracks/"+oldID+"/lyrics", nil)
	if lyr["source"] != "embedded" || !strings.Contains(fmt.Sprint(lyr["content"]), "后来写入的内嵌歌词") {
		t.Errorf("re-extracted lyrics = %v", lyr)
	}

	// Batch extraction updates every track but never overrides manual lyrics.
	code, batch, _ := admin.do(http.MethodPost, "/api/admin/lyrics/extract", map[string]any{})
	if code != http.StatusOK || batch["ok"] != true || int(batch["total"].(float64)) != 4 || int(batch["failed"].(float64)) != 0 {
		t.Fatalf("batch extract = %d %v", code, batch)
	}
	if int(batch["updated"].(float64)) != 4 {
		t.Errorf("batch updated = %v, want 4", batch["updated"])
	}
	_, lyr, _ = admin.do(http.MethodGet, "/api/tracks/"+sidecarID+"/lyrics", nil)
	if lyr["source"] != "manual" {
		t.Errorf("batch extraction must not override manual lyrics: %v", lyr)
	}
	// Clear manual override: sidecar remains higher priority than embedded.
	if code, _, _ := admin.do(http.MethodDelete, "/api/admin/tracks/"+sidecarID+"/lyrics", nil); code != http.StatusOK {
		t.Fatalf("clear manual = %d", code)
	}
	_, lyr, _ = admin.do(http.MethodGet, "/api/tracks/"+sidecarID+"/lyrics", nil)
	if lyr["source"] != "file" {
		t.Errorf("after clearing manual, sidecar should win: %v", lyr)
	}
}

func TestWebDAVEmbeddedLyrics(t *testing.T) {
	requireTool(t, "ffmpeg", "ffprobe")
	e := newTestEnv(t)
	admin := e.adminSession()
	davRoot := filepath.Join(t.TempDir(), "dav")
	genAudioAPI(t, filepath.Join(davRoot, "AlbumD", "01-dav.mp3"), "-codec:a", "libmp3lame", "-q:a", "9", "-metadata", "lyrics=WebDAV 内嵌歌词")
	dav := newFakeDAV(t, davRoot, "u", "p")
	defer dav.Close()
	code, out, _ := admin.do(http.MethodPost, "/api/admin/sources", map[string]any{
		"name": "DAV 歌词", "type": "webdav", "url": dav.URL, "username": "u", "password": "p",
		"remotePath": "/", "enabled": true, "allowCache": true, "allowTranscode": true, "scanInterval": 0,
	})
	if code != http.StatusCreated {
		t.Fatalf("create dav source = %d %v", code, out)
	}
	srcID := int64(out["id"].(float64))
	if code, _, _ := admin.do(http.MethodPost, fmt.Sprintf("/api/admin/sources/%d/scan", srcID), nil); code != http.StatusOK {
		t.Fatal("scan start failed")
	}
	if latest := waitScan(t, admin, srcID); latest["status"] != "done" {
		t.Fatalf("dav scan failed: %v", latest)
	}
	tid := trackByPath(t, admin, "01-dav.mp3")
	_, lyr, _ := admin.do(http.MethodGet, "/api/tracks/"+tid+"/lyrics", nil)
	if lyr["source"] != "embedded" || !strings.Contains(fmt.Sprint(lyr["content"]), "WebDAV 内嵌歌词") {
		t.Fatalf("webdav embedded lyrics = %v", lyr)
	}
	code, res, _ := admin.do(http.MethodPost, "/api/admin/tracks/"+tid+"/lyrics/extract", nil)
	if code != http.StatusOK || res["ok"] != true || int(res["embeddedLength"].(float64)) == 0 {
		t.Fatalf("webdav re-extract = %d %v", code, res)
	}
	code, batch, _ := admin.do(http.MethodPost, "/api/admin/lyrics/extract", map[string]any{"sourceId": srcID})
	if code != http.StatusOK || int(batch["total"].(float64)) != 1 || int(batch["failed"].(float64)) != 0 {
		t.Fatalf("webdav batch extract = %d %v", code, batch)
	}
}

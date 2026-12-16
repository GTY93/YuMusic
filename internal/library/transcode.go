package library

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type transcodeState struct {
	mu    sync.Mutex
	locks map[int64]*sync.Mutex
	sem   chan struct{}
}

func newTranscodeState(n int) *transcodeState {
	if n < 1 {
		n = 1
	}
	return &transcodeState{locks: map[int64]*sync.Mutex{}, sem: make(chan struct{}, n)}
}

// SetConcurrency resizes the global transcode semaphore at runtime. Tasks
// already running keep their slot until they finish.
func (t *transcodeState) setConcurrency(n int) {
	if n < 1 {
		n = 1
	}
	if n > 8 {
		n = 8
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if cap(t.sem) == n {
		return
	}
	t.sem = make(chan struct{}, n)
}

// SetTranscodeConcurrency applies the configured concurrency limit.
func (s *Service) SetTranscodeConcurrency(n int) { s.trans.setConcurrency(n) }

// TranscodeCached reports whether a cached compatible copy already exists.
func (s *Service) TranscodeCached(track TrackRow) bool {
	if !NeedsTranscode(track, "auto") {
		return false
	}
	st, err := os.Stat(s.transcodePath(track))
	return err == nil && st.Size() > 0
}

func (t *transcodeState) lockFor(id int64) *sync.Mutex {
	t.mu.Lock()
	defer t.mu.Unlock()
	m, ok := t.locks[id]
	if !ok {
		m = &sync.Mutex{}
		t.locks[id] = m
	}
	return m
}

// NeedsTranscode decides whether a track must be converted to MP3 before it
// can be played in a browser, honouring the user's quality preference.
func NeedsTranscode(track TrackRow, quality string) bool {
	switch quality {
	case "original":
		return false
	case "compatible":
		return track.Ext != "mp3"
	}
	return !DirectPlayable(track.Ext)
}

func sanitizeBitrate(b string) string {
	out := strings.TrimSpace(strings.ToLower(b))
	if out == "" {
		return "192k"
	}
	for _, r := range out {
		if !(r >= '0' && r <= '9') && r != 'k' {
			return "192k"
		}
	}
	return out
}

func (s *Service) transcodePath(track TrackRow) string {
	name := fmt.Sprintf("%d-%s-%s.mp3", track.ID, track.Ext, sanitizeBitrate(s.cfg.TranscodeBitrate))
	return filepath.Join(s.cfg.CacheDir, "transcode", name)
}

// EnsureTranscode returns the path of a cached MP3 copy, creating it with
// FFmpeg when necessary. Concurrent requests for the same track wait for the
// first one; global concurrency is limited by the semaphore.
func (s *Service) EnsureTranscode(ctx context.Context, track TrackRow) (string, error) {
	out := s.transcodePath(track)
	if st, err := os.Stat(out); err == nil && st.Size() > 0 {
		_ = os.Chtimes(out, time.Now(), time.Now())
		return out, nil
	}
	mu := s.trans.lockFor(track.ID)
	mu.Lock()
	defer mu.Unlock()
	if st, err := os.Stat(out); err == nil && st.Size() > 0 {
		return out, nil
	}
	src, err := s.GetSource(track.SourceID)
	if err != nil {
		return "", errors.New("曲源不存在")
	}
	if !src.AllowTranscode {
		return "", errors.New("该曲源未开启转码权限")
	}
	select {
	case s.trans.sem <- struct{}{}:
		defer func() { <-s.trans.sem }()
	case <-ctx.Done():
		return "", errors.New("等待转码任务超时")
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o750); err != nil {
		return "", err
	}
	var input string
	var headers map[string]string
	if src.Type == "local" {
		input, err = safeJoin(src.RootPath, track.Path)
		if err != nil {
			return "", errors.New("曲目路径不合法")
		}
	} else {
		pw, _ := s.SourcePassword(src)
		input = joinURL(src.URL, src.RemotePath, track.Path)
		headers = basicHeaders(src.Username, pw)
		input, headers = resolveRemoteInput(ctx, input, headers)
	}
	tmp := out + ".part"
	_ = os.Remove(tmp)
	args := []string{"-v", "error", "-y"}
	if len(headers) > 0 {
		args = append(args, "-headers", headerString(headers))
	}
	args = append(args, "-i", input, "-vn", "-map", "0:a:0", "-c:a", "libmp3lame", "-b:a", sanitizeBitrate(s.cfg.TranscodeBitrate), "-f", "mp3", tmp)
	tctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(tctx, "ffmpeg", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		_ = os.Remove(tmp)
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("转码失败：%s", truncateStr(msg, 160))
	}
	if err := os.Rename(tmp, out); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	s.EnforceCacheLimit()
	return out, nil
}

// TranscodeFile opens a transcoded MP3 for serving.
func (s *Service) TranscodeFile(ctx context.Context, track TrackRow) (*os.File, error) {
	path, err := s.EnsureTranscode(ctx, track)
	if err != nil {
		return nil, err
	}
	return os.Open(path)
}

// CacheStats summarises disk usage of the cache directory.
type CacheStats struct {
	TranscodeFiles int   `json:"transcodeFiles"`
	TranscodeBytes int64 `json:"transcodeBytes"`
	CoverFiles     int   `json:"coverFiles"`
	CoverBytes     int64 `json:"coverBytes"`
	TotalBytes     int64 `json:"totalBytes"`
	LimitBytes     int64 `json:"limitBytes"`
	FreeBytes      int64 `json:"freeBytes"`
}

// CacheStats computes current cache usage.
func (s *Service) CacheStats() CacheStats {
	st := CacheStats{LimitBytes: int64(s.cfg.CacheLimitMB) * 1024 * 1024}
	trDir := filepath.Join(s.cfg.CacheDir, "transcode")
	entries, _ := os.ReadDir(trDir)
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".mp3") {
			continue
		}
		if info, err := e.Info(); err == nil {
			st.TranscodeFiles++
			st.TranscodeBytes += info.Size()
		}
	}
	coverDir := filepath.Join(s.cfg.DataDir, "covers")
	covers, _ := os.ReadDir(coverDir)
	for _, e := range covers {
		if e.IsDir() {
			continue
		}
		if info, err := e.Info(); err == nil {
			st.CoverFiles++
			st.CoverBytes += info.Size()
		}
	}
	st.TotalBytes = st.TranscodeBytes + st.CoverBytes
	st.FreeBytes = freeDiskBytes(s.cfg.CacheDir)
	return st
}

// ClearTranscodeCache removes every cached transcoded file.
func (s *Service) ClearTranscodeCache() (int64, error) {
	dir := filepath.Join(s.cfg.CacheDir, "transcode")
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	var freed int64
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if info, err := e.Info(); err == nil {
			freed += info.Size()
		}
		_ = os.Remove(p)
	}
	return freed, nil
}

// ClearOrphanCovers deletes cached cover images that no track or album uses.
func (s *Service) ClearOrphanCovers() (int64, error) {
	used := map[string]bool{}
	rows, err := s.db.Query(`SELECT cover_file FROM tracks WHERE cover_file <> '' UNION SELECT cover_file FROM albums WHERE cover_file <> ''`)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil {
			used[n] = true
		}
	}
	rows.Close()
	dir := filepath.Join(s.cfg.DataDir, "covers")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, nil
	}
	var freed int64
	for _, e := range entries {
		if e.IsDir() || used[e.Name()] {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if info, err := e.Info(); err == nil {
			freed += info.Size()
		}
		_ = os.Remove(p)
	}
	return freed, nil
}

// EnforceCacheLimit evicts least recently used transcoded files when the
// cache exceeds its configured size.
func (s *Service) EnforceCacheLimit() {
	limit := int64(s.cfg.CacheLimitMB) * 1024 * 1024
	if limit <= 0 {
		return
	}
	dir := filepath.Join(s.cfg.CacheDir, "transcode")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type item struct {
		path string
		size int64
		at   time.Time
	}
	items := []item{}
	var total int64
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".mp3") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		items = append(items, item{filepath.Join(dir, e.Name()), info.Size(), info.ModTime()})
		total += info.Size()
	}
	if total <= limit {
		return
	}
	sort.Slice(items, func(i, j int) bool { return items[i].at.Before(items[j].at) })
	for _, it := range items {
		if total <= limit {
			break
		}
		if err := os.Remove(it.path); err == nil {
			total -= it.size
		}
	}
}

func copyWithFlush(w http.ResponseWriter, r io.Reader) (int64, error) {
	buf := make([]byte, 32*1024)
	var total int64
	fl, _ := w.(http.Flusher)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			m, werr := w.Write(buf[:n])
			total += int64(m)
			if werr != nil {
				return total, werr
			}
			if fl != nil {
				fl.Flush()
			}
		}
		if err == io.EOF {
			return total, nil
		}
		if err != nil {
			return total, err
		}
	}
}

// copyNWithFlush copies at most limit bytes, flushing after each chunk so the
// browser receives audio data with minimal latency.
func copyNWithFlush(w http.ResponseWriter, r io.Reader, limit int64) (int64, error) {
	if limit <= 0 {
		return 0, nil
	}
	buf := make([]byte, 32*1024)
	var total int64
	fl, _ := w.(http.Flusher)
	for total < limit {
		want := int64(len(buf))
		if rem := limit - total; rem < want {
			want = rem
		}
		n, err := r.Read(buf[:want])
		if n > 0 {
			m, werr := w.Write(buf[:n])
			total += int64(m)
			if werr != nil {
				return total, werr
			}
			if fl != nil {
				fl.Flush()
			}
		}
		if err == io.EOF {
			return total, nil
		}
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

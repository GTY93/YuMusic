package api

import (
	"net/http"
	"strings"
	"time"
)

// playbackReport is a lightweight client-side timing report sent by the player
// after a track starts (or fails) so the admin diagnostics page can show the
// real click-to-play experience.
type playbackReport struct {
	At            int64  `json:"at"`
	TrackID       string `json:"trackId"`
	Title         string `json:"title,omitempty"`
	Source        string `json:"source"`
	Ext           string `json:"ext"`
	Quality       string `json:"quality"`
	Transcode     bool   `json:"transcode"`
	Prefetched    bool   `json:"prefetched"`
	PrefetchState string `json:"prefetchState"`
	ClickToPlayMs int64  `json:"clickToPlayMs"`
	MetadataMs    int64  `json:"metadataMs"`
	CanPlayMs     int64  `json:"canplayMs"`
	BufferMs      int64  `json:"bufferMs"`
	Failed        bool   `json:"failed"`
	Failure       string `json:"failure,omitempty"`
	Device        string `json:"device,omitempty"`
}

func clampMs(v int64) int64 {
	if v < 0 {
		return 0
	}
	if v > 600000 {
		return 600000
	}
	return v
}

func truncateText(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) > max {
		return s[:max]
	}
	return s
}

func (s *Server) routePlayback(c *reqCtx, segs []string) {
	if len(segs) != 1 || segs[0] != "report" {
		c.fail(http.StatusNotFound, "not_found", "接口不存在")
		return
	}
	if c.r.Method != http.MethodPost {
		c.fail(http.StatusMethodNotAllowed, "method", "请求方法不允许")
		return
	}
	var in playbackReport
	if err := decodeJSON(c.r, &in); err != nil {
		c.fail(http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	in.At = time.Now().UnixMilli()
	in.TrackID = truncateText(in.TrackID, 32)
	in.Title = truncateText(in.Title, 120)
	if in.Source != "webdav" && in.Source != "local" {
		in.Source = "local"
	}
	in.Ext = truncateText(in.Ext, 12)
	in.Quality = truncateText(in.Quality, 16)
	in.PrefetchState = truncateText(in.PrefetchState, 24)
	in.Failure = truncateText(in.Failure, 200)
	in.Device = truncateText(in.Device, 64)
	in.ClickToPlayMs = clampMs(in.ClickToPlayMs)
	in.MetadataMs = clampMs(in.MetadataMs)
	in.CanPlayMs = clampMs(in.CanPlayMs)
	in.BufferMs = clampMs(in.BufferMs)

	s.playbackMu.Lock()
	s.playbackReports = append(s.playbackReports, in)
	if len(s.playbackReports) > 80 {
		s.playbackReports = s.playbackReports[len(s.playbackReports)-80:]
	}
	s.playbackMu.Unlock()

	if in.Failed && in.TrackID != "" {
		s.logs.Write("warn", "stream", "客户端播放失败：曲目 "+in.TrackID+" "+in.Failure)
	}
	c.ok(map[string]any{"ok": true})
}

type playbackSummary struct {
	Count          int              `json:"count"`
	AvgClickMs     float64          `json:"avgClickMs"`
	AvgLocalMs     float64          `json:"avgLocalMs"`
	AvgWebDAVMs    float64          `json:"avgWebdavMs"`
	AvgBufferMs    float64          `json:"avgBufferMs"`
	AvgMetadataMs  float64          `json:"avgMetadataMs"`
	AvgCanPlayMs   float64          `json:"avgCanplayMs"`
	AvgTranscodeMs float64          `json:"avgTranscodeMs"`
	SuccessRate    float64          `json:"successRate"`
	LastFailure    *playbackReport  `json:"lastFailure,omitempty"`
	LastPrefetch   string           `json:"lastPrefetch"`
	LastReport     *playbackReport  `json:"lastReport,omitempty"`
	Reports        []playbackReport `json:"reports"`
}

func (s *Server) playbackDiagnostics() map[string]any {
	s.playbackMu.Lock()
	reports := make([]playbackReport, len(s.playbackReports))
	copy(reports, s.playbackReports)
	s.playbackMu.Unlock()

	sum := playbackSummary{Count: len(reports), LastPrefetch: "idle"}
	var totalClick, localClick, davClick, buffer, meta, canplay float64
	var localN, davN, okN int
	recent := make([]playbackReport, 0, 20)
	for i := len(reports) - 1; i >= 0; i-- {
		r := reports[i]
		if len(recent) < 20 {
			recent = append(recent, r)
		}
		if sum.LastReport == nil {
			cp := r
			sum.LastReport = &cp
			sum.LastPrefetch = r.PrefetchState
			if sum.LastPrefetch == "" {
				sum.LastPrefetch = "idle"
			}
		}
		if r.Failed {
			if sum.LastFailure == nil {
				cp := r
				sum.LastFailure = &cp
			}
			continue
		}
		okN++
		totalClick += float64(r.ClickToPlayMs)
		buffer += float64(r.BufferMs)
		meta += float64(r.MetadataMs)
		canplay += float64(r.CanPlayMs)
		if r.Source == "webdav" {
			davClick += float64(r.ClickToPlayMs)
			davN++
		} else {
			localClick += float64(r.ClickToPlayMs)
			localN++
		}
	}
	if okN > 0 {
		sum.AvgClickMs = totalClick / float64(okN)
		sum.AvgBufferMs = buffer / float64(okN)
		sum.AvgMetadataMs = meta / float64(okN)
		sum.AvgCanPlayMs = canplay / float64(okN)
	}
	if localN > 0 {
		sum.AvgLocalMs = localClick / float64(localN)
	}
	if davN > 0 {
		sum.AvgWebDAVMs = davClick / float64(davN)
	}
	if sum.Count > 0 {
		sum.SuccessRate = float64(okN) / float64(sum.Count)
	}
	// Average transcode initialization time from server-side metrics.
	var trTotal float64
	var trN int
	for _, m := range s.lib.RecentMetrics(100) {
		if m.Kind == "transcode" {
			trTotal += float64(m.TotalMs)
			trN++
		}
	}
	if trN > 0 {
		sum.AvgTranscodeMs = trTotal / float64(trN)
	}
	sum.Reports = recent
	return map[string]any{
		"upstream": s.lib.UpstreamStats(),
		"client":   sum,
	}
}

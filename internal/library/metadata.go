package library

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// audioExtMIME maps supported extensions to MIME types. An empty MIME type
// means the format is recognised but not directly playable by browsers and
// must be transcoded on demand.
var audioExtMIME = map[string]string{
	".mp3":  "audio/mpeg",
	".flac": "audio/flac",
	".wav":  "audio/wav",
	".m4a":  "audio/mp4",
	".aac":  "audio/aac",
	".alac": "audio/mp4",
	".ogg":  "audio/ogg",
	".opus": "audio/ogg",
	".aiff": "audio/aiff",
	".aif":  "audio/aiff",
	".ape":  "",
	".wma":  "",
}

// IsAudioFile reports whether name has a supported audio extension.
func IsAudioFile(name string) bool {
	_, ok := audioExtMIME[strings.ToLower(filepath.Ext(name))]
	return ok
}

func normExt(ext string) string {
	e := strings.ToLower(strings.TrimSpace(ext))
	if e != "" && !strings.HasPrefix(e, ".") {
		e = "." + e
	}
	return e
}

// MimeForExt returns the MIME type browsers should receive for direct play.
func MimeForExt(ext string) string {
	return audioExtMIME[normExt(ext)]
}

// DirectPlayable reports whether the extension can be streamed to browsers
// without transcoding.
func DirectPlayable(ext string) bool {
	m, ok := audioExtMIME[normExt(ext)]
	return ok && m != ""
}

// ProbeResult is the subset of ffprobe output the library stores.
type ProbeResult struct {
	Title         string
	Artist        string
	Album         string
	AlbumArtist   string
	Genre         string
	Year          int
	TrackNo       int
	DiscNo        int
	DurationMs    int64
	Format        string
	Bitrate       int
	SampleRate    int
	BitsPerSample int
	HasCover      bool
	Lyrics        string
}

type ffprobeOut struct {
	Streams []struct {
		CodecType     string            `json:"codec_type"`
		CodecName     string            `json:"codec_name"`
		SampleRate    string            `json:"sample_rate"`
		BitRate       string            `json:"bit_rate"`
		BitsPerSample int               `json:"bits_per_sample"`
		BitsPerRaw    string            `json:"bits_per_raw_sample"`
		Tags          map[string]string `json:"tags"`
		Disposition   struct {
			AttachedPic int `json:"attached_pic"`
		} `json:"disposition"`
	} `json:"streams"`
	Format struct {
		FormatName string            `json:"format_name"`
		Duration   string            `json:"duration"`
		BitRate    string            `json:"bit_rate"`
		Size       string            `json:"size"`
		Tags       map[string]string `json:"tags"`
	} `json:"format"`
}

// Probe runs ffprobe against a local path or remote URL and extracts tags,
// technical properties and embedded lyrics.
func Probe(ctx context.Context, input string, headers map[string]string) (ProbeResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	// Resolve remote redirects ourselves so credentials are never forwarded to
	// an unauthorised cross-host target (e.g. OpenList signed storage URLs).
	lyricHeaders := headers
	probeInput := input
	if strings.HasPrefix(input, "http://") || strings.HasPrefix(input, "https://") {
		probeInput, headers = resolveRemoteInput(ctx, input, headers)
	}
	args := []string{"-v", "quiet", "-print_format", "json", "-show_format", "-show_streams"}
	if len(headers) > 0 {
		args = append(args, "-headers", headerString(headers))
	}
	args = append(args, probeInput)
	cmd := exec.CommandContext(ctx, "ffprobe", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return ProbeResult{}, fmt.Errorf("ffprobe: %s", truncateStr(msg, 200))
	}
	var out ffprobeOut
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		return ProbeResult{}, fmt.Errorf("ffprobe json: %w", err)
	}
	res := ProbeResult{}
	tags := map[string]string{}
	for k, v := range out.Format.Tags {
		tags[strings.ToLower(k)] = v
	}
	var codec string
	var streamTags map[string]string
	for _, st := range out.Streams {
		if st.CodecType == "video" && st.Disposition.AttachedPic == 1 {
			res.HasCover = true
		}
		if st.CodecType == "audio" {
			codec = st.CodecName
			if st.SampleRate != "" {
				res.SampleRate, _ = strconv.Atoi(st.SampleRate)
			}
			if st.BitRate != "" {
				res.Bitrate, _ = strconv.Atoi(st.BitRate)
			}
			if st.BitsPerSample > 0 {
				res.BitsPerSample = st.BitsPerSample
			} else if st.BitsPerRaw != "" {
				res.BitsPerSample, _ = strconv.Atoi(st.BitsPerRaw)
			}
			streamTags = st.Tags
		}
	}
	// Stream level tags fill in missing format tags (common in MP4/M4A).
	for k, v := range streamTags {
		lk := strings.ToLower(k)
		if _, ok := tags[lk]; !ok {
			tags[lk] = v
		}
	}
	get := func(keys ...string) string {
		for _, k := range keys {
			if v := strings.TrimSpace(tags[k]); v != "" {
				return v
			}
		}
		return ""
	}
	res.Title = get("title")
	res.Artist = get("artist", "album_artist", "albumartist", "author", "performer")
	res.Album = get("album")
	res.AlbumArtist = get("album_artist", "albumartist")
	res.Genre = get("genre")
	// Generic FFprobe tags are only a fallback: extract ID3v2 USLT/SYLT,
	// Vorbis comments and MP4 ©lyr directly so synchronized lyrics and formats
	// that FFprobe does not expose are covered.
	res.Lyrics = get("lyrics", "unsyncedlyrics", "syncedlyrics")
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(input), "."))
	lctx, lcancel := context.WithTimeout(context.Background(), 20*time.Second)
	if embedded, lerr := ExtractEmbeddedLyrics(lctx, input, lyricHeaders, ext, 0); lerr == nil && strings.TrimSpace(embedded) != "" {
		res.Lyrics = embedded
	}
	lcancel()
	if y := get("date", "year", "creation_time"); y != "" {
		res.Year = leadingInt(y)
	}
	res.TrackNo = leadingInt(get("track", "tracknumber"))
	res.DiscNo = leadingInt(get("disc", "discnumber"))
	if res.DiscNo == 0 {
		res.DiscNo = 1
	}
	if out.Format.Duration != "" {
		if secs, err := strconv.ParseFloat(out.Format.Duration, 64); err == nil {
			res.DurationMs = int64(secs * 1000)
		}
	}
	if out.Format.BitRate != "" && res.Bitrate == 0 {
		res.Bitrate, _ = strconv.Atoi(out.Format.BitRate)
	}
	res.Format = strings.ToUpper(strings.TrimPrefix(strings.ToLower(filepath.Ext(input)), "."))
	if codec != "" {
		up := strings.ToUpper(codec)
		if up == "ALAC" {
			res.Format = "ALAC"
		}
	}
	return res, nil
}

// ExtractCover writes the first embedded picture as a JPEG file at outPath.
func ExtractCover(ctx context.Context, input, outPath string, headers map[string]string) error {
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	if strings.HasPrefix(input, "http://") || strings.HasPrefix(input, "https://") {
		input, headers = resolveRemoteInput(ctx, input, headers)
	}
	args := []string{"-v", "error", "-y"}
	if len(headers) > 0 {
		args = append(args, "-headers", headerString(headers))
	}
	args = append(args, "-i", input, "-an", "-map", "0:v:0", "-frames:v", "1", "-vf", "scale='min(600,iw)':-2", "-f", "image2", "-q:v", "4", outPath)
	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return errors.New("no embedded cover")
	}
	return nil
}

// resolveRemoteInput follows redirects with the safe upstream client and
// returns the final URL plus headers that are safe to forward: credentials are
// dropped whenever the final host differs from the configured source host.
func resolveRemoteInput(ctx context.Context, rawURL string, headers map[string]string) (string, map[string]string) {
	hdr := http.Header{}
	for k, v := range headers {
		hdr.Set(k, v)
	}
	hdr.Set("Range", "bytes=0-0")
	resp, _, err := doUpstream(ctx, http.MethodGet, rawURL, hdr, "", "")
	if err != nil || resp == nil {
		return rawURL, headers
	}
	finalURL := rawURL
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	resp.Body.Close()
	from, err1 := url.Parse(rawURL)
	to, err2 := url.Parse(finalURL)
	if err1 == nil && err2 == nil && !strings.EqualFold(from.Host, to.Host) {
		return finalURL, nil
	}
	return finalURL, headers
}

func headerString(h map[string]string) string {
	var b strings.Builder
	for k, v := range h {
		b.WriteString(k)
		b.WriteString(": ")
		b.WriteString(v)
		b.WriteString("\r\n")
	}
	return b.String()
}

func leadingInt(s string) int {
	s = strings.TrimSpace(s)
	end := 0
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0
	}
	n, _ := strconv.Atoi(s[:end])
	return n
}

func truncateStr(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// QualityLabel renders a human readable quality summary such as
// "16bit / 44.1kHz".
func QualityLabel(bits, sampleRate, bitrate int) string {
	parts := []string{}
	if bits > 0 {
		parts = append(parts, strconv.Itoa(bits)+"bit")
	}
	if sampleRate > 0 {
		khz := float64(sampleRate) / 1000
		if khz == float64(int(khz)) {
			parts = append(parts, strconv.Itoa(int(khz))+"kHz")
		} else {
			parts = append(parts, strconv.FormatFloat(khz, 'f', 1, 64)+"kHz")
		}
	}
	if len(parts) == 0 && bitrate > 0 {
		parts = append(parts, strconv.Itoa(bitrate/1000)+"kbps")
	}
	return strings.Join(parts, " / ")
}

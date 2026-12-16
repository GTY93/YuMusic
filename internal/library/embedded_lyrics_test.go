package library

import (
	"bytes"
	"context"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func requireFFmpeg(t *testing.T) {
	t.Helper()
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not available: %v", tool, err)
		}
	}
}

func genAudio(t *testing.T, path string, args ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	base := []string{"-v", "error", "-y", "-f", "lavfi", "-i", "sine=frequency=440:duration=0.2"}
	base = append(base, args...)
	base = append(base, path)
	cmd := exec.Command("ffmpeg", base...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg %v: %v\n%s", args, err, out)
	}
}

func TestExtractEmbeddedLyricsRealFiles(t *testing.T) {
	requireFFmpeg(t)
	dir := t.TempDir()
	cases := []struct {
		name string
		ext  string
		args []string
		text string
	}{
		{"mp3", "mp3", []string{"-codec:a", "libmp3lame", "-q:a", "9", "-metadata", "lyrics=[00:00.00]MP3 lyric line"}, "[00:00.00]MP3 lyric line"},
		{"flac", "flac", []string{"-codec:a", "flac", "-metadata", "lyrics=FLAC lyric line"}, "FLAC lyric line"},
		{"m4a", "m4a", []string{"-codec:a", "aac", "-metadata", "lyrics=M4A lyric line"}, "M4A lyric line"},
		{"ogg", "ogg", []string{"-codec:a", "libvorbis", "-metadata", "lyrics=OGG lyric line"}, "OGG lyric line"},
		{"opus", "opus", []string{"-codec:a", "libopus", "-metadata", "lyrics=OPUS lyric line"}, "OPUS lyric line"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(dir, "sample."+c.ext)
			genAudio(t, path, c.args...)
			got, err := ExtractEmbeddedLyrics(context.Background(), path, nil, c.ext, 0)
			if err != nil {
				t.Fatalf("extract: %v", err)
			}
			if !strings.Contains(got, c.text) {
				t.Fatalf("lyrics = %q, want contains %q", got, c.text)
			}
		})
	}
}

func buildID3v2(major byte, frames []byte) []byte {
	body := frames
	size := len(body)
	sync := []byte{byte((size >> 21) & 0x7f), byte((size >> 14) & 0x7f), byte((size >> 7) & 0x7f), byte(size & 0x7f)}
	out := append([]byte{'I', 'D', '3', major, 0, 0}, sync...)
	return append(out, body...)
}

func id3Frame(major byte, id string, data []byte) []byte {
	var b bytes.Buffer
	b.WriteString(id)
	if major == 3 {
		_ = binary.Write(&b, binary.BigEndian, uint32(len(data)))
	} else {
		n := len(data)
		b.Write([]byte{byte((n >> 21) & 0x7f), byte((n >> 14) & 0x7f), byte((n >> 7) & 0x7f), byte(n & 0x7f)})
	}
	b.Write([]byte{0, 0})
	b.Write(data)
	return b.Bytes()
}

func utf16LEBOM(s string) []byte {
	out := []byte{0xff, 0xfe}
	for _, r := range s {
		out = append(out, byte(r), byte(r>>8))
	}
	return out
}

func TestID3USLTAndSYLT(t *testing.T) {
	// ID3v2.3 USLT with UTF-16LE BOM and empty descriptor.
	uslt := []byte{1, 'e', 'n', 'g', 0, 0}
	uslt = append(uslt, utf16LEBOM("普通文本歌词第一行\n第二行")...)
	tag := buildID3v2(3, id3Frame(3, "USLT", uslt))
	path := filepath.Join(t.TempDir(), "uslt.mp3")
	if err := os.WriteFile(path, tag, 0o640); err != nil {
		t.Fatal(err)
	}
	got, err := ExtractEmbeddedLyrics(context.Background(), path, nil, "mp3", 0)
	if err != nil || !strings.Contains(got, "普通文本歌词第一行") || !strings.Contains(got, "第二行") {
		t.Fatalf("USLT extraction = %q, %v", got, err)
	}

	// ID3v2.4 SYLT with millisecond timestamps.
	var sylt bytes.Buffer
	sylt.Write([]byte{3, 'e', 'n', 'g', 2, 1, 0}) // UTF-8, lang, ms, content type, empty descriptor
	for _, e := range []struct {
		text string
		ms   uint32
	}{{"第一句", 1000}, {"第二句", 2500}} {
		sylt.WriteString(e.text)
		sylt.WriteByte(0)
		_ = binary.Write(&sylt, binary.BigEndian, e.ms)
	}
	// Also include a USLT frame: synchronized lyrics must win.
	plain := []byte{3, 'e', 'n', 'g', 0}
	plain = append(plain, []byte("普通歌词")...)
	frames := append(id3Frame(4, "SYLT", sylt.Bytes()), id3Frame(4, "USLT", plain)...)
	tag2 := buildID3v2(4, frames)
	path2 := filepath.Join(t.TempDir(), "sylt.mp3")
	if err := os.WriteFile(path2, tag2, 0o640); err != nil {
		t.Fatal(err)
	}
	got2, err := ExtractEmbeddedLyrics(context.Background(), path2, nil, "mp3", 0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got2, "[00:01.00]第一句") || !strings.Contains(got2, "[00:02.50]第二句") {
		t.Fatalf("SYLT extraction = %q", got2)
	}
}

func TestEmbeddedLyricsOverHTTPRange(t *testing.T) {
	requireFFmpeg(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "remote.flac")
	genAudio(t, path, "-codec:a", "flac", "-metadata", "lyrics=远程内嵌歌词")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// Server supporting Range (like WebDAV/OpenList).
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Basic "+basicAuth("u", "p") {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		http.ServeContent(w, r, "remote.flac", time.Time{}, bytes.NewReader(raw))
	}))
	defer ts.Close()
	headers := basicHeaders("u", "p")
	got, err := ExtractEmbeddedLyrics(context.Background(), ts.URL+"/remote.flac", headers, "flac", int64(len(raw)))
	if err != nil || !strings.Contains(got, "远程内嵌歌词") {
		t.Fatalf("range extraction = %q, %v", got, err)
	}

	// Server ignoring Range (returns 200 with the whole small file).
	ts2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/flac")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
	}))
	defer ts2.Close()
	got2, err := ExtractEmbeddedLyrics(context.Background(), ts2.URL+"/remote.flac", nil, "flac", 0)
	if err != nil || !strings.Contains(got2, "远程内嵌歌词") {
		t.Fatalf("full-body extraction = %q, %v", got2, err)
	}
}

func TestParseAPEv2Lyrics(t *testing.T) {
	// Minimal trailing APEv2 tag with a Lyrics item.
	var item bytes.Buffer
	val := []byte("APE 内嵌歌词")
	_ = binary.Write(&item, binary.LittleEndian, uint32(len(val)))
	_ = binary.Write(&item, binary.LittleEndian, uint32(0))
	item.WriteString("Lyrics")
	item.WriteByte(0)
	item.Write(val)
	tagSize := 32 + item.Len()
	var footer bytes.Buffer
	footer.WriteString("APETAGEX")
	_ = binary.Write(&footer, binary.LittleEndian, uint32(2000))
	_ = binary.Write(&footer, binary.LittleEndian, uint32(tagSize))
	_ = binary.Write(&footer, binary.LittleEndian, uint32(1))
	_ = binary.Write(&footer, binary.LittleEndian, uint32(0))
	footer.Write(make([]byte, 8))
	data := append(item.Bytes(), footer.Bytes()...)
	path := filepath.Join(t.TempDir(), "ape.mp3")
	if err := os.WriteFile(path, data, 0o640); err != nil {
		t.Fatal(err)
	}
	got, err := ExtractEmbeddedLyrics(context.Background(), path, nil, "mp3", 0)
	if err != nil || !strings.Contains(got, "APE 内嵌歌词") {
		t.Fatalf("APEv2 extraction = %q, %v", got, err)
	}
}

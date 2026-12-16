package library

import (
	"strings"
	"testing"
)

func TestSafeJoin(t *testing.T) {
	root := t.TempDir()
	cases := []struct {
		rel  string
		want string // "" means allowed
	}{
		{"a/b.mp3", "allowed"},
		{"/a/b.mp3", "allowed"},
		{"../outside.mp3", "denied"},
		{"a/../../outside.mp3", "denied"},
		{"..\\outside.mp3", "denied"},
		{"a/./b.mp3", "allowed"},
	}
	for _, c := range cases {
		_, err := safeJoin(root, c.rel)
		if c.want == "allowed" && err != nil {
			t.Errorf("safeJoin(%q) unexpected error: %v", c.rel, err)
		}
		if c.want == "denied" && err == nil {
			t.Errorf("safeJoin(%q) should have been rejected", c.rel)
		}
	}
}

func TestValidateSource(t *testing.T) {
	s := &Service{}
	valid := []Source{
		{Name: "本地", Type: "local", RootPath: "/music"},
		{Name: "远程", Type: "webdav", URL: "https://dav.example.com", RemotePath: "/music"},
		{Name: "内网", Type: "webdav", URL: "http://192.168.1.10:5244/dav", Username: "u", Password: "p"},
	}
	for i, src := range valid {
		if err := s.validateSource(&src); err != nil {
			t.Errorf("valid[%d] rejected: %v", i, err)
		}
	}
	invalid := []Source{
		{Name: "", Type: "local", RootPath: "/music"},
		{Name: "x", Type: "ftp", RootPath: "/music"},
		{Name: "x", Type: "local", RootPath: "relative/path"},
		{Name: "x", Type: "webdav", URL: ""},
		{Name: "x", Type: "webdav", URL: "ftp://example.com"},
		{Name: "x", Type: "webdav", URL: "https://user:pass@example.com"},
		{Name: "x", Type: "webdav", URL: "https://example.com?x=1"},
		{Name: "x", Type: "webdav", URL: "https://example.com\r\nX: y"},
		{Name: "x", Type: "webdav", URL: "https://example.com", RemotePath: "/music/../../etc"},
	}
	for i, src := range invalid {
		if err := s.validateSource(&src); err == nil {
			t.Errorf("invalid[%d] accepted: %+v", i, src)
		}
	}
}

func TestNeedsTranscodeAndQuality(t *testing.T) {
	mp3 := TrackRow{Ext: "mp3"}
	flac := TrackRow{Ext: "flac"}
	ape := TrackRow{Ext: "ape"}
	if NeedsTranscode(mp3, "auto") {
		t.Error("mp3 should play directly")
	}
	if NeedsTranscode(flac, "auto") {
		t.Error("flac should play directly")
	}
	if !NeedsTranscode(ape, "auto") {
		t.Error("ape needs transcode in auto mode")
	}
	if NeedsTranscode(ape, "original") {
		t.Error("original mode must not transcode")
	}
	if !NeedsTranscode(flac, "compatible") {
		t.Error("compatible mode transcodes non-mp3")
	}
	if NeedsTranscode(mp3, "compatible") {
		t.Error("compatible mode keeps mp3")
	}
	if got := QualityLabel(16, 44100, 0); got != "16bit / 44.1kHz" {
		t.Errorf("QualityLabel = %q", got)
	}
	if got := QualityLabel(0, 0, 320000); got != "320kbps" {
		t.Errorf("QualityLabel bitrate = %q", got)
	}
	if MimeForExt("mp3") != "audio/mpeg" || MimeForExt(".flac") != "audio/flac" || MimeForExt("ape") != "" {
		t.Error("MimeForExt mapping wrong")
	}
	if !DirectPlayable("mp3") || DirectPlayable("wma") {
		t.Error("DirectPlayable wrong")
	}
	if !IsAudioFile("a/b/c.FLAC") || IsAudioFile("cover.jpg") {
		t.Error("IsAudioFile wrong")
	}
}

func TestJoinURL(t *testing.T) {
	got := joinURL("https://dav.example.com/dav/", "/音乐/专辑", "歌曲 1.mp3")
	want := "https://dav.example.com/dav/" + "%E9%9F%B3%E4%B9%90/" + "%E4%B8%93%E8%BE%91/" + "%E6%AD%8C%E6%9B%B2%201.mp3"
	if got != want {
		t.Errorf("joinURL = %q, want %q", got, want)
	}
	if strings.Contains(joinURL("https://x", "/", "a.mp3"), "//a.mp3") {
		t.Error("joinURL produced double slash")
	}
}

func TestCoverNameDeterministic(t *testing.T) {
	a := coverName(1, "Album/song.mp3")
	b := coverName(1, "Album/song.mp3")
	c := coverName(2, "Album/song.mp3")
	if a != b || a == c || !strings.HasSuffix(a, ".jpg") {
		t.Fatalf("coverName not deterministic: %q %q %q", a, b, c)
	}
}

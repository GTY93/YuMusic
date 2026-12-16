package library

import (
	"net/url"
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

func TestParseByteRange(t *testing.T) {
	cases := []struct {
		in         string
		start, end int64
		ok         bool
	}{
		{"bytes=0-", 0, -1, true},
		{"bytes=0-99", 0, 99, true},
		{"bytes=100-299", 100, 299, true},
		{"bytes=-500", 0, 0, false},
		{"bytes=0-10,20-30", 0, 0, false},
		{"items=0-1", 0, 0, false},
		{"bytes=20-10", 0, 0, false},
	}
	for _, c := range cases {
		s, e, ok := parseByteRange(c.in)
		if ok != c.ok || (ok && (s != c.start || e != c.end)) {
			t.Errorf("parseByteRange(%q) = %d,%d,%v", c.in, s, e, ok)
		}
	}
}

func TestRedirectSafety(t *testing.T) {
	mustURL := func(raw string) *url.URL {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	if !sameHostRedirectSafe(mustURL("https://dav.example.com/a"), mustURL("https://dav.example.com/b")) {
		t.Error("same host redirect should be allowed")
	}
	if !sameHostRedirectSafe(mustURL("https://openlist.example.com/dav/a.mp3"), mustURL("https://cdn.other.example.com/file")) {
		t.Error("cross-host public redirect (OpenList) should be allowed")
	}
	if sameHostRedirectSafe(mustURL("https://openlist.example.com/a"), mustURL("http://127.0.0.1:8080/x")) {
		t.Error("redirect to loopback from public host must be blocked")
	}
	if sameHostRedirectSafe(mustURL("https://openlist.example.com/a"), mustURL("file:///etc/passwd")) {
		t.Error("non-http redirect must be blocked")
	}
	if !sameHostRedirectSafe(mustURL("http://127.0.0.1:5244/a"), mustURL("http://127.0.0.1:9000/b")) {
		t.Error("local-to-local redirect should be allowed")
	}
	// Hardened checks: private/link-local/metadata targets, userinfo, downgrade.
	blocked := [][2]string{
		{"https://openlist.example.com/a", "https://10.0.0.5/secret"},
		{"https://openlist.example.com/a", "https://192.168.1.1/x"},
		{"https://openlist.example.com/a", "http://169.254.169.254/latest/meta-data/"},
		{"https://openlist.example.com/a", "https://user:pass@cdn.example.com/x"},
		{"https://openlist.example.com/a", "http://cdn.example.com/x"},
		{"https://openlist.example.com/a", "https://service.local/x"},
		{"https://openlist.example.com/a", "https://2130706433/x"},
		{"https://openlist.example.com/a", "javascript:alert(1)"},
	}
	for _, pair := range blocked {
		if sameHostRedirectSafe(mustURL(pair[0]), mustURL(pair[1])) {
			t.Errorf("unsafe redirect should be blocked: %s -> %s", pair[0], pair[1])
		}
	}
	if sameHostRedirectSafe(mustURL("https://dav.example.com/a"), mustURL("http://dav.example.com/a")) {
		t.Error("HTTPS -> HTTP downgrade on same host must be blocked")
	}
	if !sameHostRedirectSafe(mustURL("http://192.168.1.10:5244/a"), mustURL("http://192.168.1.20:9000/b")) {
		t.Error("LAN self-hosted redirect to another LAN host should be allowed")
	}
}

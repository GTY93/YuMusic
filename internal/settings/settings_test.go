package settings

import (
	"path/filepath"
	"testing"

	"yumusic/internal/db"
)

func newSettings(t *testing.T) (*Service, func() *Service) {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "yumusic.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := db.Migrate(d); err != nil {
		t.Fatal(err)
	}
	s, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	return s, func() *Service {
		s2, err := New(d)
		if err != nil {
			t.Fatal(err)
		}
		return s2
	}
}

func TestDefaultsAndSave(t *testing.T) {
	s, reload := newSettings(t)
	def := s.Get()
	if def.SiteName == "" || def.DefaultTheme != "system" || def.BackupKeep != 10 {
		t.Fatalf("unexpected defaults: %+v", def)
	}
	if !def.PrefetchEnabled {
		t.Fatal("prefetch should default to enabled")
	}
	v := def
	v.SiteName = "我的音乐"
	v.GuestAccess = true
	v.TranscodeBitrate = "320k"
	v.TranscodeConcurrency = 99
	v.BackupKeep = 0
	v.DefaultTheme = "dark"
	if err := s.Save(v); err != nil {
		t.Fatal(err)
	}
	got := reload().Get()
	if got.SiteName != "我的音乐" || !got.GuestAccess || got.TranscodeBitrate != "320k" || got.DefaultTheme != "dark" {
		t.Fatalf("saved values not persisted: %+v", got)
	}
	if got.TranscodeConcurrency != 4 {
		t.Errorf("concurrency not clamped: %d", got.TranscodeConcurrency)
	}
	if got.BackupKeep != 10 {
		t.Errorf("backup keep not clamped: %d", got.BackupKeep)
	}
	pub := s.Public()
	if _, ok := pub["transcodeBitrate"]; ok {
		t.Error("public settings must not expose admin-only fields")
	}
	if pub["siteName"] != "我的音乐" {
		t.Errorf("public siteName = %v", pub["siteName"])
	}
	if pub["prefetchEnabled"] != true {
		t.Errorf("public prefetchEnabled = %v", pub["prefetchEnabled"])
	}
	v2 := got
	v2.PrefetchEnabled = false
	if err := s.Save(v2); err != nil {
		t.Fatal(err)
	}
	if reload().Get().PrefetchEnabled {
		t.Error("prefetchEnabled=false was not persisted")
	}
}

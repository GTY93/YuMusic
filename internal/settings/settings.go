package settings

import (
	"database/sql"
	"encoding/json"
	"strconv"
	"sync"
)

// Values is the admin-editable site configuration stored in the settings table.
type Values struct {
	SiteName             string `json:"siteName"`
	SiteDescription      string `json:"siteDescription"`
	DefaultTheme         string `json:"defaultTheme"`
	GuestAccess          bool   `json:"guestAccess"`
	RegistrationEnabled  bool   `json:"registrationEnabled"`
	ScanIntervalMinutes  int    `json:"scanIntervalMinutes"`
	TranscodeBitrate     string `json:"transcodeBitrate"`
	TranscodeConcurrency int    `json:"transcodeConcurrency"`
	CacheLimitMB         int    `json:"cacheLimitMB"`
	DefaultQuality       string `json:"defaultQuality"`
	BackupIntervalHours  int    `json:"backupIntervalHours"`
	BackupKeep           int    `json:"backupKeep"`
	PrefetchEnabled      bool   `json:"prefetchEnabled"`
}

// Defaults returns the built-in defaults.
func Defaults() Values {
	return Values{
		SiteName:             "宇见 · 音乐",
		SiteDescription:      "私人音乐库：整理、播放和记录",
		DefaultTheme:         "system",
		GuestAccess:          false,
		RegistrationEnabled:  false,
		ScanIntervalMinutes:  0,
		TranscodeBitrate:     "192k",
		TranscodeConcurrency: 1,
		CacheLimitMB:         4096,
		DefaultQuality:       "auto",
		BackupIntervalHours:  0,
		BackupKeep:           10,
		PrefetchEnabled:      true,
	}
}

// Service caches settings in memory and persists changes to SQLite.
type Service struct {
	db *sql.DB
	mu sync.RWMutex
	v  Values
}

// New loads settings from the database, filling missing keys with defaults.
func New(db *sql.DB) (*Service, error) {
	s := &Service{db: db, v: Defaults()}
	rows, err := db.Query(`SELECT key, value FROM settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		m[k] = v
	}
	applyMap(&s.v, m)
	return s, nil
}

func applyMap(v *Values, m map[string]string) {
	if x, ok := m["site_name"]; ok && x != "" {
		v.SiteName = x
	}
	if x, ok := m["site_description"]; ok {
		v.SiteDescription = x
	}
	if x, ok := m["default_theme"]; ok && (x == "system" || x == "dark" || x == "light") {
		v.DefaultTheme = x
	}
	if x, ok := m["guest_access"]; ok {
		v.GuestAccess = x == "true" || x == "1"
	}
	if x, ok := m["registration_enabled"]; ok {
		v.RegistrationEnabled = x == "true" || x == "1"
	}
	if x, ok := m["scan_interval_minutes"]; ok {
		if n, err := strconv.Atoi(x); err == nil && n >= 0 {
			v.ScanIntervalMinutes = n
		}
	}
	if x, ok := m["transcode_bitrate"]; ok && x != "" {
		v.TranscodeBitrate = x
	}
	if x, ok := m["transcode_concurrency"]; ok {
		if n, err := strconv.Atoi(x); err == nil && n > 0 {
			v.TranscodeConcurrency = n
		}
	}
	if x, ok := m["cache_limit_mb"]; ok {
		if n, err := strconv.Atoi(x); err == nil && n >= 0 {
			v.CacheLimitMB = n
		}
	}
	if x, ok := m["default_quality"]; ok && (x == "auto" || x == "original" || x == "compatible") {
		v.DefaultQuality = x
	}
	if x, ok := m["backup_interval_hours"]; ok {
		if n, err := strconv.Atoi(x); err == nil && n >= 0 {
			v.BackupIntervalHours = n
		}
	}
	if x, ok := m["backup_keep"]; ok {
		if n, err := strconv.Atoi(x); err == nil && n > 0 {
			v.BackupKeep = n
		}
	}
	if x, ok := m["prefetch_enabled"]; ok {
		v.PrefetchEnabled = x == "true" || x == "1"
	}
}

// Reload refreshes the in-memory values from the database (used after a
// backup restore).
func (s *Service) Reload() {
	v := Defaults()
	rows, err := s.db.Query(`SELECT key, value FROM settings`)
	if err == nil {
		defer rows.Close()
		m := map[string]string{}
		for rows.Next() {
			var k, val string
			if rows.Scan(&k, &val) == nil {
				m[k] = val
			}
		}
		applyMap(&v, m)
	}
	s.mu.Lock()
	s.v = v
	s.mu.Unlock()
}

// Get returns a copy of the current values.
func (s *Service) Get() Values {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.v
}

// Save persists the given values.
func (s *Service) Save(v Values) error {
	if v.SiteName == "" {
		v.SiteName = "宇见 · 音乐"
	}
	if v.TranscodeBitrate == "" {
		v.TranscodeBitrate = "192k"
	}
	if v.TranscodeConcurrency < 1 {
		v.TranscodeConcurrency = 1
	}
	if v.TranscodeConcurrency > 4 {
		v.TranscodeConcurrency = 4
	}
	if v.CacheLimitMB < 0 {
		v.CacheLimitMB = 0
	}
	if v.ScanIntervalMinutes < 0 {
		v.ScanIntervalMinutes = 0
	}
	if v.BackupIntervalHours < 0 {
		v.BackupIntervalHours = 0
	}
	if v.BackupKeep < 1 {
		v.BackupKeep = 10
	}
	pairs := map[string]string{
		"site_name":             v.SiteName,
		"site_description":      v.SiteDescription,
		"default_theme":         v.DefaultTheme,
		"guest_access":          strconv.FormatBool(v.GuestAccess),
		"registration_enabled":  strconv.FormatBool(v.RegistrationEnabled),
		"scan_interval_minutes": strconv.Itoa(v.ScanIntervalMinutes),
		"transcode_bitrate":     v.TranscodeBitrate,
		"transcode_concurrency": strconv.Itoa(v.TranscodeConcurrency),
		"cache_limit_mb":        strconv.Itoa(v.CacheLimitMB),
		"default_quality":       v.DefaultQuality,
		"backup_interval_hours": strconv.Itoa(v.BackupIntervalHours),
		"backup_keep":           strconv.Itoa(v.BackupKeep),
		"prefetch_enabled":      strconv.FormatBool(v.PrefetchEnabled),
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	for k, val := range pairs {
		if _, err := tx.Exec(`INSERT INTO settings(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, k, val); err != nil {
			tx.Rollback()
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.mu.Lock()
	s.v = v
	s.mu.Unlock()
	return nil
}

// Public returns the subset safe to expose to unauthenticated clients.
func (s *Service) Public() map[string]any {
	v := s.Get()
	return map[string]any{
		"siteName":        v.SiteName,
		"siteDescription": v.SiteDescription,
		"defaultTheme":    v.DefaultTheme,
		"guestAccess":     v.GuestAccess,
		"prefetchEnabled": v.PrefetchEnabled,
	}
}

// MarshalJSON is used when embedding settings into API responses.
func (v Values) MarshalJSON() ([]byte, error) {
	type alias Values
	return json.Marshal(alias(v))
}

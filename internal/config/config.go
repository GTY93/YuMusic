package config

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config holds runtime configuration. Everything is driven by environment
// variables so the same binary works in Docker Compose and bare-metal setups.
type Config struct {
	Port             string
	DataDir          string
	CacheDir         string
	BackupDir        string
	AdminUser        string
	AdminPassword    string
	SecretKey        []byte
	TranscodeBitrate string
	ScanInterval     time.Duration
	MaxTranscodes    int
	CacheLimitMB     int
}

// Load reads configuration from the environment and prepares directories.
func Load() (*Config, error) {
	c := &Config{
		Port:             env("YM_PORT", "8096"),
		DataDir:          env("YM_DATA_DIR", "/data"),
		CacheDir:         env("YM_CACHE_DIR", "/cache"),
		BackupDir:        env("YM_BACKUP_DIR", "/backups"),
		AdminUser:        env("YM_ADMIN_USER", "admin"),
		AdminPassword:    os.Getenv("YM_ADMIN_PASSWORD"),
		TranscodeBitrate: env("YM_TRANSCODE_BITRATE", "192k"),
		MaxTranscodes:    envInt("YM_MAX_TRANSCODES", 1),
		CacheLimitMB:     envInt("YM_CACHE_LIMIT_MB", 4096),
	}
	if v := env("YM_SCAN_INTERVAL", ""); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			c.ScanInterval = d
		}
	}
	for _, dir := range []string{c.DataDir, c.CacheDir, c.BackupDir, filepath.Join(c.DataDir, "covers")} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, fmt.Errorf("create directory %s: %w", dir, err)
		}
		if err := checkDirWritable(dir); err != nil {
			return nil, fmt.Errorf("directory %s is not writable by the current user (container runs as uid/gid 1000): fix host mount ownership with `chown -R 1000:1000` (%w)", dir, err)
		}
	}
	key, err := loadSecret(c.DataDir)
	if err != nil {
		return nil, err
	}
	c.SecretKey = key
	return c, nil
}

func env(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func envInt(k string, def int) int {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return def
}

func checkDirWritable(dir string) error {
	f, err := os.CreateTemp(dir, ".ym-write-test-*")
	if err != nil {
		return err
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return nil
}

// loadSecret returns the 32 byte key used to encrypt WebDAV credentials. The
// key is persisted in the data directory so container restarts keep existing
// ciphertext readable. YM_SECRET_KEY may override it.
func loadSecret(dataDir string) ([]byte, error) {
	if v := os.Getenv("YM_SECRET_KEY"); v != "" {
		sum := sha256.Sum256([]byte(v))
		return sum[:], nil
	}
	path := filepath.Join(dataDir, "secret.key")
	if b, err := os.ReadFile(path); err == nil && len(b) >= 32 {
		return b[:32], nil
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, key, 0o600); err != nil {
		return nil, err
	}
	return key, nil
}

// RandomPassword returns a readable random password for first-run admin setup.
func RandomPassword() string {
	const alphabet = "abcdefghjkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "changeme-please"
	}
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b)
}

// RandomToken returns a hex token of n random bytes.
func RandomToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

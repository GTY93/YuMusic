package library

import (
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
)

func freeDiskBytes(path string) int64 {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0
	}
	return int64(st.Bavail) * int64(st.Bsize)
}

func dirSize(path string) int64 {
	var total int64
	entries, err := os.ReadDir(path)
	if err != nil {
		return 0
	}
	for _, e := range entries {
		if info, err := e.Info(); err == nil && !info.IsDir() {
			total += info.Size()
		}
	}
	return total
}

// safeJoin resolves rel inside root and refuses any path that escapes the
// configured source directory. It is the single choke point used before
// touching local media files.
func safeJoin(root, rel string) (string, error) {
	base, err := filepath.Abs(root)
	if err != nil {
		return "", errors.New("曲源根目录无效")
	}
	norm := strings.ReplaceAll(rel, "\\", "/")
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return "", errors.New("路径超出曲源目录")
		}
	}
	clean := path.Clean("/" + norm)
	target := filepath.Join(base, filepath.FromSlash(strings.TrimPrefix(clean, "/")))
	if target != base && !strings.HasPrefix(target, base+string(filepath.Separator)) {
		return "", errors.New("路径超出曲源目录")
	}
	return target, nil
}

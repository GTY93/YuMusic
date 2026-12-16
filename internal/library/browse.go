package library

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/studio-b12/gowebdav"
)

// BrowseEntry describes one directory entry inside a source.
type BrowseEntry struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	IsDir   bool   `json:"isDir"`
	Size    int64  `json:"size"`
	ModTime int64  `json:"modTime"`
	Audio   bool   `json:"audio"`
}

// BrowseSource lists a directory inside a local or WebDAV source. It never
// escapes the configured root: local paths are resolved and checked against
// the root directory, remote paths are joined to the WebDAV root.
func (s *Service) BrowseSource(ctx context.Context, src Source, rel string) (string, []BrowseEntry, error) {
	if src.Type == "local" {
		base, err := filepath.Abs(src.RootPath)
		if err != nil {
			return "", nil, errors.New("曲源根目录无效")
		}
		clean := path.Clean("/" + strings.ReplaceAll(rel, "\\", "/"))
		target := filepath.Join(base, filepath.FromSlash(strings.TrimPrefix(clean, "/")))
		if target != base && !strings.HasPrefix(target, base+string(filepath.Separator)) {
			return "", nil, errors.New("路径超出曲源目录")
		}
		info, err := os.Stat(target)
		if err != nil {
			return "", nil, errors.New("无法访问目录：" + err.Error())
		}
		if !info.IsDir() {
			return "", nil, errors.New("目标不是目录")
		}
		entries, err := os.ReadDir(target)
		if err != nil {
			return "", nil, errors.New("读取目录失败：" + err.Error())
		}
		out := make([]BrowseEntry, 0, len(entries))
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".") {
				continue
			}
			ei, err := e.Info()
			if err != nil {
				continue
			}
			p := path.Join(clean, e.Name())
			out = append(out, BrowseEntry{Name: e.Name(), Path: p, IsDir: e.IsDir(), Size: ei.Size(), ModTime: ei.ModTime().UnixMilli(), Audio: !e.IsDir() && IsAudioFile(e.Name())})
		}
		sortEntries(out)
		if len(out) > 500 {
			out = out[:500]
		}
		return clean, out, nil
	}

	// WebDAV
	pw, err := s.SourcePassword(src)
	if err != nil {
		return "", nil, err
	}
	root := src.RemotePath
	if root == "" {
		root = "/"
	}
	if !strings.HasPrefix(root, "/") {
		root = "/" + root
	}
	clean := path.Clean(root + "/" + strings.TrimPrefix(path.Clean("/"+rel), "/"))
	if !strings.HasPrefix(clean+"/", strings.TrimSuffix(root, "/")+"/") {
		return "", nil, errors.New("路径超出曲源目录")
	}
	var client *gowebdav.Client
	if src.ID > 0 {
		client = s.davClientFor(src, pw)
	} else {
		client = newDavClient(src.URL, src.Username, pw)
	}
	type result struct {
		entries []os.FileInfo
		err     error
	}
	ch := make(chan result, 1)
	go func() {
		list, err := client.ReadDir(clean)
		ch <- result{list, err}
	}()
	var list []os.FileInfo
	select {
	case <-ctx.Done():
		return "", nil, errors.New("连接超时")
	case r := <-ch:
		if r.err != nil {
			return "", nil, errors.New("读取远程目录失败：" + r.err.Error())
		}
		list = r.entries
	}
	out := make([]BrowseEntry, 0, len(list))
	for _, info := range list {
		name := info.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		p := path.Join(clean, name)
		out = append(out, BrowseEntry{Name: name, Path: p, IsDir: info.IsDir(), Size: info.Size(), ModTime: info.ModTime().UnixMilli(), Audio: !info.IsDir() && IsAudioFile(name)})
	}
	sortEntries(out)
	if len(out) > 500 {
		out = out[:500]
	}
	return clean, out, nil
}

func sortEntries(list []BrowseEntry) {
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].IsDir != list[j].IsDir {
			return list[i].IsDir
		}
		return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name)
	})
}

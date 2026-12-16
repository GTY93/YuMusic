package library

import (
	"encoding/base64"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"github.com/studio-b12/gowebdav"
)

func newHTTPTransport() *http.Transport {
	return &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ResponseHeaderTimeout: 25 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConns:          16,
		MaxIdleConnsPerHost:   8,
	}
}

func base64Encode(s string) string {
	return base64.StdEncoding.EncodeToString([]byte(s))
}

// davWalk recursively lists root using WebDAV PROPFIND. Depth is limited to
// avoid runaway recursion on misbehaving servers.
func davWalk(client *gowebdav.Client, root string, fn func(fullPath string, info os.FileInfo) error) error {
	queue := []string{root}
	visited := map[string]bool{}
	for len(queue) > 0 {
		dir := queue[0]
		queue = queue[1:]
		if visited[dir] {
			continue
		}
		visited[dir] = true
		entries, err := client.ReadDir(dir)
		if err != nil {
			if dir == root {
				return err
			}
			continue
		}
		for _, info := range entries {
			full := info.Name()
			if p, ok := info.(interface{ Path() string }); ok {
				full = p.Path()
			} else {
				full = path.Join(dir, info.Name())
			}
			if info.IsDir() {
				if strings.HasPrefix(info.Name(), ".") {
					continue
				}
				queue = append(queue, strings.TrimSuffix(full, "/")+"/")
				continue
			}
			if err := fn(full, info); err != nil {
				return err
			}
		}
		if len(visited) > 2000 {
			break
		}
	}
	return nil
}

var _ fs.DirEntry // keep io/fs referenced for older Go versions

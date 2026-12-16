package library

import (
	"encoding/base64"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/studio-b12/gowebdav"
)

var (
	transportOnce   sync.Once
	sharedTransport *http.Transport
)

// newHTTPTransport returns the process-wide transport shared by the streaming
// proxy and every WebDAV client. Reusing one transport keeps a single
// connection pool alive across track switches (HTTP keep-alive) instead of
// opening a fresh pool for every request.
func newHTTPTransport() *http.Transport {
	transportOnce.Do(func() {
		sharedTransport = &http.Transport{
			Proxy: http.ProxyFromEnvironment,
			DialContext: (&net.Dialer{
				Timeout:   8 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          64,
			MaxIdleConnsPerHost:   16,
			IdleConnTimeout:       120 * time.Second,
			TLSHandshakeTimeout:   8 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
			ResponseHeaderTimeout: 20 * time.Second,
			DisableCompression:    true,
		}
	})
	return sharedTransport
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

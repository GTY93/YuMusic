package library

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync"
	"time"
)

// upstreamTrace records connection reuse and timing for one upstream request.
type upstreamTrace struct {
	mu           sync.Mutex
	start        time.Time
	connectStart time.Time
	tlsStart     time.Time
	connectMs    int64
	tlsMs        int64
	ttfbMs       int64
	reused       bool
}

func (t *upstreamTrace) clientTrace() *httptrace.ClientTrace {
	return &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) {
			t.mu.Lock()
			t.reused = info.Reused
			t.mu.Unlock()
		},
		ConnectStart: func(network, addr string) {
			t.mu.Lock()
			t.connectStart = time.Now()
			t.mu.Unlock()
		},
		ConnectDone: func(network, addr string, err error) {
			t.mu.Lock()
			if err == nil && !t.connectStart.IsZero() {
				t.connectMs = time.Since(t.connectStart).Milliseconds()
			}
			t.mu.Unlock()
		},
		TLSHandshakeStart: func() {
			t.mu.Lock()
			t.tlsStart = time.Now()
			t.mu.Unlock()
		},
		TLSHandshakeDone: func(cs tls.ConnectionState, err error) {
			_ = cs
			t.mu.Lock()
			if err == nil && !t.tlsStart.IsZero() {
				t.tlsMs = time.Since(t.tlsStart).Milliseconds()
			}
			t.mu.Unlock()
		},
		GotFirstResponseByte: func() {
			t.mu.Lock()
			t.ttfbMs = time.Since(t.start).Milliseconds()
			t.mu.Unlock()
		},
	}
}

func (t *upstreamTrace) snapshot() (connectMs, tlsMs, ttfbMs int64, reused bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.connectMs, t.tlsMs, t.ttfbMs, t.reused
}

func isStaleConnError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	s := strings.ToLower(err.Error())
	for _, needle := range []string{
		"connection reset", "broken pipe", "server closed idle connection",
		"use of closed network connection", "connection refused", "http2: client connection lost",
		"unexpected eof", "eof",
	} {
		if strings.Contains(s, needle) {
			return true
		}
	}
	return false
}

// doUpstream performs an upstream request with connection tracing and a single
// retry when a kept-alive connection was closed by the remote end.
func doUpstream(ctx context.Context, method, rawURL string, hdr http.Header, user, pass string) (*http.Response, *upstreamTrace, error) {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		tr := &upstreamTrace{start: time.Now()}
		req, err := http.NewRequestWithContext(ctx, method, rawURL, nil)
		if err != nil {
			return nil, tr, err
		}
		for k, vals := range hdr {
			for _, v := range vals {
				req.Header.Add(k, v)
			}
		}
		if user != "" || pass != "" {
			req.SetBasicAuth(user, pass)
		}
		req.Header.Set("Accept-Encoding", "identity")
		if req.Header.Get("User-Agent") == "" {
			req.Header.Set("User-Agent", "YuMusic/3.0")
		}
		req = req.WithContext(httptrace.WithClientTrace(req.Context(), tr.clientTrace()))
		resp, err := httpClient.Do(req)
		if err == nil {
			return resp, tr, nil
		}
		lastErr = err
		if ctx.Err() != nil || attempt == 1 || !isStaleConnError(err) {
			break
		}
	}
	return nil, nil, lastErr
}

// sameHostRedirectSafe validates redirect targets. Same-host redirects are
// always allowed (except HTTPS -> HTTP downgrades). Cross-host redirects are
// allowed for public OpenList/AList signed URLs, but targets must be HTTP(S)
// without embedded credentials and must not point at loopback, private,
// link-local, unspecified or multicast addresses when the original host is
// public. This blocks SSRF via redirects while keeping OpenList compatible.
func sameHostRedirectSafe(from, to *url.URL) bool {
	if from == nil || to == nil {
		return false
	}
	if to.Scheme != "http" && to.Scheme != "https" {
		return false
	}
	if to.User != nil || to.Hostname() == "" {
		return false
	}
	if strings.EqualFold(from.Scheme, "https") && strings.EqualFold(to.Scheme, "http") {
		return false
	}
	if strings.EqualFold(from.Host, to.Host) {
		return true
	}
	if isLocalOrPrivateHost(from.Hostname()) {
		return true
	}
	return !isLocalOrPrivateHost(to.Hostname())
}

func isLocalOrPrivateHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	h = strings.TrimSuffix(h, ".")
	if h == "" {
		return true
	}
	if h == "localhost" || strings.HasSuffix(h, ".localhost") ||
		strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".internal") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
			ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast()
	}
	// Numeric-only hosts that are not valid IP literals (e.g. 2130706433)
	// are treated as unsafe.
	numeric := true
	for _, r := range h {
		if !((r >= '0' && r <= '9') || r == '.') {
			numeric = false
			break
		}
	}
	return numeric
}

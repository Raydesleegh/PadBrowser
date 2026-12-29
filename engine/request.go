package main

import (
	"bytes"
	"context"
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

const maxResource = 10 << 20

type response struct {
	CacheSeconds int64             `json:"cache,omitempty"`
	Status       int               `json:"status"`
	Headers      map[string]string `json:"headers"`
	Cookies      []string          `json:"cookies"`
	Error        string            `json:"error,omitempty"`
}

func dropHopHeaders(h http.Header) {
	for _, name := range strings.Split(h.Get("Connection"), ",") {
		h.Del(strings.TrimSpace(name))
	}
	for _, name := range []string{"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization", "Te", "Trailer", "Transfer-Encoding", "Upgrade", "Content-Length"} {
		h.Del(name)
	}
}

// RoundTrip deliberately returns redirects individually to WebKit. It must
// update its own URL, cookies and origin, not just receive the final page.
func fetch(ctx context.Context, tr http.RoundTripper, method, address string, headers map[string]string, body []byte, blockAds bool) (response, []byte) {
	return fetchTo(ctx, tr, method, address, headers, body, blockAds, nil)
}

type watchPolicy struct {
	id       string
	endpoint *mediaEndpoint
}
type watchKey struct{}

// A nil sink is the buffered interface used by tests. Production sends headers
// once, then borrowed chunks synchronously; local synthetic responses are small.
type responseSink func(*response, []byte) bool

const chunkSize = 64 << 10

var filterSlot = make(chan struct{}, 1)
var webBytes, webRequests, h2Requests atomic.Uint64

func fetchTo(ctx context.Context, tr http.RoundTripper, method, address string, headers map[string]string, body []byte, blockAds bool, send responseSink) (response, []byte) {
	fail := func(msg string) (response, []byte) { return response{Error: msg}, nil }
	req, err := http.NewRequestWithContext(ctx, method, address, bytes.NewReader(body))
	if err != nil || (req.URL.Scheme != "http" && req.URL.Scheme != "https") || req.URL.Hostname() == "" || req.URL.User != nil || method == "CONNECT" {
		return fail("不支持此请求")
	}
	host := filterHost(req.URL)
	if blockAds && isAdRequest(host, req.URL.Path) {
		blockedRequests.Add(1)
		return response{Status: http.StatusNoContent, Headers: map[string]string{"Cache-Control": "no-store"}}, nil
	}
	if req.URL.Path == adStylePath && req.Method == http.MethodGet {
		var css []byte
		if blockAds {
			css = adCSS
			if youtubeHost(host) {
				css = append(css[:len(css):len(css)], youtubeCSS...)
			}
		}
		return response{Status: 200, Headers: map[string]string{"Content-Type": "text/css", "Cache-Control": "no-store"}}, css
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	anonymous := cacheRequest(req)
	dropHopHeaders(req.Header)
	req.Header.Del("Host")
	req.Header.Del("Accept-Encoding") // Transport handles gzip and decompression.
	if strings.HasPrefix(req.URL.Path, socketPath) {
		return socketRequest(ctx, tr, req, body)
	}
	res, err := tr.RoundTrip(req)
	if err != nil {
		var unknown x509.UnknownAuthorityError
		var bad x509.CertificateInvalidError
		var host x509.HostnameError
		if errors.As(err, &unknown) || errors.As(err, &bad) || errors.As(err, &host) {
			return fail("网站证书验证失败，请检查系统时间和根证书")
		}
		return fail("无法通过节点访问网站，请检查网络、节点参数和系统时间")
	}
	defer res.Body.Close()
	webRequests.Add(1)
	if res.ProtoMajor == 2 {
		h2Requests.Add(1)
	}
	if req.Method != "HEAD" && res.StatusCode != 304 && res.ContentLength > maxResource {
		return fail(tooLarge)
	}
	h := res.Header
	dropHopHeaders(h)
	out := response{Status: res.StatusCode, Headers: map[string]string{}, Cookies: h.Values("Set-Cookie")}

	kind, _, _ := strings.Cut(h.Get("Content-Type"), ";")
	kind = strings.ToLower(strings.TrimSpace(kind))
	if anonymous && res.StatusCode == 200 {
		out.CacheSeconds = publicLifetime(h, kind, time.Now())
	}
	h.Del("Set-Cookie")
	modifiable := res.StatusCode == 200 && req.Method != "HEAD" && h.Get("Content-Encoding") == ""
	html := modifiable && kind == "text/html" && host != "accounts.google.com" && host != "accounts.youtube.com" && host != "consent.youtube.com" && !(youtubeHost(host) && strings.HasPrefix(req.URL.Path, "/signin"))
	player := modifiable && blockAds && youtubeHost(host) && (html || (kind == "application/json" && strings.HasPrefix(req.URL.Path, "/youtubei/v1/")))
	var data []byte
	if player || send == nil {
		if player {
			// Serialize full-document rewrites across tabs. Normal resources bypass this gate.
			select {
			case filterSlot <- struct{}{}:
				defer func() { <-filterSlot }()
			case <-ctx.Done():
				return fail(interrupted)
			}
		}
		data, err = readBounded(res.Body, res.ContentLength, maxResource)
		if err != nil {
			return fail(err.Error())
		}
		original := data
		if player {
			if html {
				data = filterPlayerHTML(data)
			} else {
				data = filterPlayerAPI(data)
			}
		}
		if html && len(data) > 0 {
			data = withPageResources(data, blockAds)
		}
		if !bytes.Equal(original, data) {
			removeValidators(h)
		}
	} else if html {
		removeValidators(h)
	}
	h.Del("Alt-Svc")
	h.Del("Link")
	h.Set("X-DNS-Prefetch-Control", "off")
	// UIWebView media and WebSockets may bypass NSURLProtocol. Restrict them
	// without replacing a site's own (possibly stricter) policy.
	media := "'none'"
	if policy, ok := ctx.Value(watchKey{}).(watchPolicy); ok && html && method == "GET" && req.URL.Scheme == "https" &&
		(req.URL.Host == "www.youtube.com" || req.URL.Host == "m.youtube.com") && req.URL.EscapedPath() == "/watch" &&
		policy.id != "" && youtubeID(req.URL) == policy.id && len(req.URL.Query()["v"]) == 1 {
		media = policy.endpoint.root
		h.Set("Cache-Control", "no-store") // This document is tied to a single playback.
	}
	h.Add("Content-Security-Policy", "connect-src http: https:; media-src "+media+"; object-src 'none'; worker-src 'none'")
	for k, v := range h {
		out.Headers[k] = strings.Join(v, ", ")
	}
	if send == nil {
		return out, data
	}
	if !send(&out, nil) {
		return fail(interrupted)
	}
	if h.Get("Location") != "" {
		switch res.StatusCode {
		case 301, 302, 303, 307, 308:
			return response{}, nil
		}
	}
	if player {
		if !sendChunks(send, data) {
			return fail(interrupted)
		}
	} else if err := streamResource(ctx, res.Body, html, blockAds, send); err != nil {
		return fail(err.Error())
	}
	return response{}, nil
}

func withPageResources(data []byte, blockAds bool) []byte {
	// Keep the document's original BOM and doctype, and avoid binary encodings.
	start := 0
	if bytes.HasPrefix(data, []byte{0xef, 0xbb, 0xbf}) {
		start = 3
	}
	head := data[start:min(len(data), start+2048)]
	if bytes.IndexByte(head, 0) >= 0 {
		return data
	}
	if i := bytes.Index(bytes.ToLower(head), []byte("<!doctype")); i >= 0 {
		if n := bytes.IndexByte(head[i:], '>'); n >= 0 {
			start += i + n + 1
		}
	}
	tag := `<script src="` + socketPath + `adapter.js"></script>`
	if blockAds {
		tag += `<link rel="stylesheet" href="` + adStylePath + `">`
	}
	b := make([]byte, 0, len(data)+len(tag))
	b = append(b, data[:start]...)
	b = append(b, tag...)
	return append(b, data[start:]...)
}

const tooLarge = "单个资源超过 10 MiB，已停止加载"
const interrupted = "下载中断或超时"

func removeValidators(h http.Header) {
	for _, name := range []string{"ETag", "Content-MD5", "Digest", "Last-Modified"} {
		h.Del(name)
	}
}

// Never allocate from an unbounded server length. Read one extra byte even
// for chunked/gzip responses. Only this reader sees the original byte limit.
func readBounded(r io.Reader, size int64, limit int) ([]byte, error) {
	var b bytes.Buffer
	if size > 0 && size <= int64(limit) {
		b.Grow(int(size) + bytes.MinRead)
	}
	if _, err := b.ReadFrom(io.LimitReader(r, int64(limit)+1)); err != nil {
		return nil, errors.New(interrupted)
	}
	if b.Len() > limit {
		return nil, errors.New(tooLarge)
	}
	return b.Bytes(), nil
}

func sendChunks(send responseSink, data []byte) bool {
	for len(data) > 0 {
		n := min(chunkSize, len(data))
		if !send(nil, data[:n]) {
			return false
		}
		data = data[n:]
	}
	return true
}

func streamResource(ctx context.Context, r io.Reader, html, ads bool, send responseSink) error {
	buf := make([]byte, chunkSize)
	left := maxResource
	if html {
		// Only the BOM and doctype need looking ahead. Never tokenize a partial
		// YouTube document; those take the guarded full rewrite above.
		n, err := io.ReadFull(r, buf[:2051])
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return errors.New(interrupted)
		}
		if n != 0 && !send(nil, withPageResources(buf[:n], ads)) {
			return errors.New(interrupted)
		}
		left -= n
	}
	for {
		if ctx.Err() != nil {
			return errors.New(interrupted)
		}
		n, err := r.Read(buf[:min(left+1, len(buf))])
		if n > left {
			return errors.New(tooLarge)
		}
		if n != 0 && !send(nil, buf[:n]) {
			return errors.New(interrupted)
		}
		left -= n
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return errors.New(interrupted)
		}
	}
}

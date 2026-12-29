package main

import (
	"bytes"
	"context"
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"strings"
)

const maxResource = 10 << 20

type response struct {
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers"`
	Cookies []string          `json:"cookies"`
	Error   string            `json:"error,omitempty"`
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
	data, err := io.ReadAll(io.LimitReader(res.Body, maxResource+1))
	if err != nil {
		return fail("下载中断或超时")
	}
	if len(data) > maxResource {
		return fail("单个资源超过 10 MiB，已停止加载")
	}
	h := res.Header
	dropHopHeaders(h)
	out := response{Status: res.StatusCode, Headers: map[string]string{}, Cookies: h.Values("Set-Cookie")}
	h.Del("Set-Cookie")
	if res.StatusCode == http.StatusOK && h.Get("Content-Encoding") == "" && len(data) > 0 {
		kind, _, _ := strings.Cut(h.Get("Content-Type"), ";")
		youtube := blockAds && youtubeHost(host)
		original := data
		switch strings.ToLower(strings.TrimSpace(kind)) {
		case "text/html":
			// Leave account and verification documents unmodified.
			if host == "accounts.google.com" || host == "accounts.youtube.com" || host == "consent.youtube.com" ||
				(youtubeHost(host) && strings.HasPrefix(req.URL.Path, "/signin")) {
				break
			}
			if youtube {
				data = filterPlayerHTML(data)
			}
			data = withPageResources(data, blockAds)
		case "application/json":
			if youtube && strings.HasPrefix(req.URL.Path, "/youtubei/v1/") {
				data = filterPlayerAPI(data)
			}
		}
		if !bytes.Equal(original, data) {
			h.Del("ETag")
			h.Del("Content-MD5")
			h.Del("Digest")
		}
	}
	h.Del("Alt-Svc")
	h.Del("Link")
	h.Set("X-DNS-Prefetch-Control", "off")
	// UIWebView media and WebSockets may bypass NSURLProtocol. Restrict them
	// without replacing a site's own (possibly stricter) policy.
	h.Add("Content-Security-Policy", "connect-src http: https:; media-src 'none'; object-src 'none'; worker-src 'none'")
	for k, v := range h {
		out.Headers[k] = strings.Join(v, ", ")
	}
	return out, data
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

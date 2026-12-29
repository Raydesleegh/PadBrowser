package main

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

// The private iOS cache never guesses freshness or reuses account data. This
// predicate is also applied before looking up an existing entry.
func cacheRequest(req *http.Request) bool {
	if req.Method != "GET" || req.URL.Scheme != "https" || req.URL.RawQuery != "" || req.URL.User != nil || req.ContentLength != 0 {
		return false
	}
	for _, k := range []string{"Cookie", "Authorization", "Proxy-Authorization", "Range", "Cache-Control", "Pragma", "Origin", "If-Match", "If-None-Match", "If-Modified-Since", "If-Unmodified-Since", "If-Range"} {
		if req.Header.Get(k) != "" {
			return false
		}
	}
	return true
}

func publicLifetime(h http.Header, kind string, now time.Time) int64 {
	switch kind {
	case "image/png", "image/gif", "image/jpeg", "image/webp", "image/x-icon", "text/css", "application/javascript", "text/javascript", "font/woff", "font/woff2":
	default:
		return 0
	}
	if len(h.Values("Set-Cookie")) != 0 || len(h.Values("Vary")) != 0 || h.Get("Content-Encoding") != "" || h.Get("Pragma") != "" {
		return 0
	}
	public := false
	var ttl int64
	for _, d := range strings.Split(strings.ToLower(strings.Join(h.Values("Cache-Control"), ",")), ",") {
		key, value, has := strings.Cut(strings.TrimSpace(d), "=")
		switch key {
		case "public":
			public = !has
		case "immutable":
		case "max-age":
			if ttl != 0 {
				return 0
			}
			n, err := strconv.ParseInt(value, 10, 32)
			if err != nil || n <= 0 {
				return 0
			}
			ttl = n
		default:
			return 0
		}
	}
	if !public || ttl <= 0 {
		return 0
	}
	var age int64
	if v := h.Get("Age"); v != "" {
		var err error
		age, err = strconv.ParseInt(v, 10, 32)
		if err != nil || age < 0 {
			return 0
		}
	}
	if v := h.Get("Date"); v != "" {
		t, err := http.ParseTime(v)
		if err != nil {
			return 0
		}
		age = max(age, int64(now.Sub(t)/time.Second))
	}
	return max(0, min(ttl-age, 3600))
}

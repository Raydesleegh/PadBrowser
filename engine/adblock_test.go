package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func fixture(req *http.Request, kind, body string) *http.Response {
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {kind}},
		Request: req, Body: io.NopCloser(strings.NewReader(body))}
}

func TestAdRequests(t *testing.T) {
	calls := 0
	tr := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		return fixture(r, "text/plain", "original"), nil
	})
	start := blockedRequests.Load()
	blocked := []string{"https://X.DOUBLECLICK.net.:443/a", "https://pagead2.googlesyndication.com/pagead/js/adsbygoogle.js",
		"https://www.youtube.com/api/stats/ads?aaa", "https://m.youtube.com/pagead/viewthroughconversion/12",
		"https://www.youtube-nocookie.com/get_midroll_info", "https://youtubei.googleapis.com/youtubei/v1/player/ad_break", "https://pos.baidu.com/x"}
	for _, address := range blocked {
		r, b := fetch(context.Background(), tr, "GET", address, nil, nil, true)
		if r.Status != 204 || len(b) != 0 || r.Headers["Cache-Control"] != "no-store" {
			t.Errorf("not blocked: %s", address)
		}
	}
	if calls != 0 || blockedRequests.Load() != start+uint64(len(blocked)) {
		t.Fatal("forwarded or miscounted blocked requests")
	}
	for _, address := range []string{"https://notdoubleclick.net/x", "https://doubleclick.net.example.org", "https://r1.googlevideo.com/videoplayback?ad=1", "https://www.youtube.com/youtubei/v1/player", "https://www.youtube.com/api/stats/adsomething", "https://example.com/?u=doubleclick.net", "https://notyoutube.com/pagead/a"} {
		r, _ := fetch(context.Background(), tr, "GET", address, nil, nil, true)
		if r.Status != 200 {
			t.Errorf("overblocked: %s", address)
		}
	}
	if r, _ := fetch(context.Background(), tr, "GET", blocked[0], nil, nil, false); r.Status != 200 {
		t.Fatal("disabled filter still active")
	}
}

func TestYouTubeFiltering(t *testing.T) {
	const player = `{"adPlacements":[{"ad":true}],"playerAds":[],"adSlots":[],"adBreakHeartbeatParams":{},"streamingData":{"n":9007199254740993,"name":"adSlots"}}`
	const prefix = "\ufeff<!doctype html>"
	const page = prefix + `<html><script nonce="test">var ytInitialPlayerResponse = ` + player + `;window.test=1;</script></html>`
	const api = ")]}'\n" + `{"playerResponse":` + player + `,"other":{"adSlots":1}}`
	tr := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		res := fixture(r, "text/html; charset=utf-8", page)
		if strings.HasPrefix(r.URL.Path, "/youtubei/") {
			res = fixture(r, "application/json", api)
		}
		res.Header.Set("Content-Security-Policy", "script-src 'self'")
		res.Header.Set("ETag", "old")
		return res, nil
	})
	call := func(host, path string, on bool) (response, string) {
		r, b := fetch(context.Background(), tr, "GET", "https://"+host+path, nil, nil, on)
		return r, string(b)
	}
	for _, host := range []string{"www.youtube.com", "example.com"} {
		for _, on := range []bool{true, false} {
			yt := host == "www.youtube.com" && on
			r, html := call(host, "/watch", on)
			if !strings.HasPrefix(html, prefix+`<script src=`) || !strings.Contains(html, `;window.test=1;</script></html>`) || !strings.Contains(html, "9007199254740993") || strings.Contains(html, adStylePath) != on || strings.Contains(html, "adPlacements") == yt {
				t.Fatal(html)
			}
			if csp := r.Headers["Content-Security-Policy"]; !strings.Contains(csp, "media-src 'none'") || !strings.Contains(csp, "script-src 'self'") {
				t.Fatal("lost CSP")
			}
			r, reply := call(host, "/youtubei/v1/player", on)
			if !yt && reply != api || yt && (strings.Contains(reply, "playerAds") || !strings.Contains(reply, `"other":{"adSlots":1}`) || !strings.HasPrefix(reply, ")]}'\n") || r.Headers["Etag"] != "") {
				t.Fatal(reply)
			}
			_, js := call(host, socketPath+"adapter.js", on)
			if !strings.Contains(js, "window.WebSocket") || strings.Contains(js, "__padVideoTaps") != (host == "www.youtube.com") {
				t.Fatal("video tap handling must depend on the host, not the ad switch")
			}
			if strings.Contains(js, "MediaSource") || strings.Contains(js, "__padMedia") {
				t.Fatal("the document-start adapter must not change the player's media capabilities")
			}
			r, css := call(host, adStylePath, on)
			if r.Headers["Content-Type"] != "text/css" || strings.Contains(css, "adsbygoogle") != on || strings.Contains(css, "ytm-ad-slot-renderer") != yt {
				t.Fatal("wrong CSS", host, on)
			}
		}
	}
	for _, bad := range []string{`{"adSlots":[]} trailing`, `{"playerAds":`, "[]", `{"adSlots":"` + strings.Repeat("-", maxPlayerJSON) + `"}`} {
		if !bytes.Equal(filterPlayerAPI([]byte(bad)), []byte(bad)) {
			t.Error("modified unknown JSON")
		}
	}
	const text = `<!--<script>ytInitialPlayerResponse = ` + player + `</script>--><p>ytInitialPlayerResponse = ` + player + `</p>`
	if string(filterPlayerHTML([]byte(text))) != text {
		t.Fatal("modified text outside script")
	}
}

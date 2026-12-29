package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

const verificationReply = `{"playabilityStatus":{"status":"LOGIN_REQUIRED","reason":"Sign in to confirm you’re not a bot"}}`

func TestYouTubeVerificationRetry(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	link := "https://m.youtube.com/watch?v=" + sampleID
	const agent = "test-webview"
	tr := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case "https://www.youtube.com/youtubei/v1/player?prettyPrint=false":
			if r.Header.Get("Cookie") != "" {
				t.Error("browser cookie on guest API")
			}
			return fixture(r, "application/json", verificationReply), nil
		case "https://www.youtube.com/watch?v=" + sampleID:
			if r.UserAgent() != agent {
				t.Error("wrong browser agent")
			}
			player := verificationReply
			if r.Header.Get("Cookie") == "sample=verified" {
				player = sampleStream
			}
			return fixture(r, "text/html", `<script>var ytInitialPlayerResponse = `+player+`;</script>`), nil
		case "https://manifest.googlevideo.com/master/index.m3u8":
			if r.Header.Get("Cookie") != "" || r.UserAgent() != agent {
				t.Error("media headers incorrect")
			}
			return fixture(r, "application/vnd.apple.mpegurl", "#EXTM3U\n#EXTINF:5,\nclip.ts\n#EXT-X-ENDLIST\n"), nil
		case "https://manifest.googlevideo.com/master/clip.ts":
			if r.Header.Get("Cookie") != "" {
				t.Error("cookie copied to segment")
			}
			return fixture(r, "video/mp2t", "sample data"), nil
		default:
			t.Error("unexpected upstream")
			return nil, errStream
		}
	})
	for _, cookie := range []string{"", "sample=stale"} {
		local, err := startPlayback(ctx, tr, link, youtubeSession{cookie, agent})
		if local != "" || err != errYouTubeLogin {
			t.Fatalf("expected verification prompt, got %v", err)
		}
	}
	local, err := startPlayback(ctx, tr, link, youtubeSession{"sample=verified", agent})
	if err != nil {
		t.Fatal(err)
	}
	playlist := playGet(t, local, "", 200)
	lines := strings.Split(playlist, "\n")
	if len(lines) < 3 || playGet(t, lines[2], "", 200) != "sample data" {
		t.Fatal("retry failed to stream")
	}
}

func TestWatchNeverForwardsSession(t *testing.T) {
	for _, tc := range []struct {
		location string
		want     error
	}{
		{"https://accounts.google.com/ServiceLogin", errYouTubeLogin},
		{"https://consent.youtube.com/", errYouTubeLogin},
		{"https://sub.www.youtube.com/other", errVideoNetwork},
		{"https://googlevideo.com/video", errVideoNetwork},
		{"https://www.youtube.com:8443/other", errVideoNetwork},
		{"http://www.youtube.com/other", errVideoNetwork},
	} {
		tr := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() != "https://www.youtube.com/watch?v="+sampleID {
				t.Fatal("followed redirect")
			}
			res := fixture(r, "text/html", "")
			res.StatusCode = 302
			res.Header.Set("Location", tc.location)
			return res, nil
		})
		_, _, err := resolveYouTube(context.Background(), &http.Client{Transport: tr}, sampleID, youtubeSession{cookie: "sample=private"})
		if err != tc.want {
			t.Errorf("redirect to %s: got %v", tc.location, err)
		}
	}
}

func TestYouTubePlaybackDecisions(t *testing.T) {
	for _, tc := range []struct {
		data string
		want error
	}{
		{verificationReply, errYouTubeLogin},
		{`{"playabilityStatus":{"status":"ERROR","reason":"请登录以确认你不是机器人"}}`, errYouTubeLogin},
		{`{"playabilityStatus":{"status":"UNPLAYABLE","reason":"Members only"}}`, errVideoRestricted},
		{`{"videoDetails":{"videoId":"abcdefghI_0"},"playabilityStatus":{"status":"OK"}}`, errVideoFormat},
	} {
		tr := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path != "/watch" {
				t.Fatal("unexpected anonymous retry")
			}
			return fixture(r, "text/html", `<script>var ytInitialPlayerResponse = `+tc.data+`;</script>`), nil
		})
		_, _, err := resolveYouTube(context.Background(), &http.Client{Transport: tr}, sampleID, youtubeSession{cookie: "sample=private"})
		if err != tc.want {
			t.Errorf("wrong decision: %v", err)
		}
	}
}

func TestAccountPageNotModified(t *testing.T) {
	const page = "<!doctype html><title>Sign in</title>"
	tr := roundTripFunc(func(r *http.Request) (*http.Response, error) { return fixture(r, "text/html", page), nil })
	for _, host := range []string{"accounts.google.com/ServiceLogin", "www.youtube.com/signin", "accounts.youtube.com/", "consent.youtube.com/"} {
		_, data := fetch(context.Background(), tr, "GET", "https://"+host, nil, nil, true)
		if string(data) != page {
			t.Errorf("modified account page: %s", host)
		}
	}
}

func TestVerificationOrRateLimit(t *testing.T) {
	for _, tc := range []struct {
		body string
		want error
	}{
		{"Too Many Requests", errVideoRate},
		{`<form id="captcha-form">`, errYouTubeLogin},
	} {
		res := fixture(nil, "text/html", tc.body)
		res.StatusCode = http.StatusTooManyRequests
		if _, err := readPlayerResponse(res); err != tc.want {
			t.Errorf("unexpected decision %v", err)
		}
	}
}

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
		local, err := startPlayback(ctx, tr, link, youtubeSession{cookie: cookie, agent: agent})
		if local != "" || err != errYouTubeLogin {
			t.Fatalf("expected verification prompt, got %v", err)
		}
	}
	local, err := startPlayback(ctx, tr, link, youtubeSession{cookie: "sample=verified", agent: agent})
	if err != nil {
		t.Fatal(err)
	}
	playlist := playGet(t, local, "", 200)
	lines := strings.Split(playlist, "\n")
	if len(lines) < 3 || playGet(t, lines[2], "", 200) != "sample data" {
		t.Fatal("retry failed to stream")
	}
}

func TestWatchMobileRedirect(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	const mobile = "https://m.youtube.com/watch?v=" + sampleID
	steps := []struct{ address, cookie, location string }{
		{"https://www.youtube.com/watch?v=" + sampleID, "desktop=1", mobile},
		{mobile, "mobile=1", "?v=" + sampleID + "&app=m"},
		{mobile + "&app=m", "mobile=1", ""},
		{"https://manifest.googlevideo.com/master/index.m3u8", "", ""},
	}
	tr := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if len(steps) == 0 || r.URL.String() != steps[0].address || r.Header.Get("Cookie") != steps[0].cookie || r.UserAgent() != "webview" {
			t.Fatalf("unexpected request or credentials: %s", r.URL)
		}
		step := steps[0]
		steps = steps[1:]
		if step.location != "" {
			res := fixture(r, "text/html", "")
			res.StatusCode = 302
			res.Header.Set("Location", step.location)
			return res, nil
		}
		if r.URL.Path == "/watch" {
			return fixture(r, "text/html", `<script>var ytInitialPlayerResponse = `+sampleStream+`;</script>`), nil
		}
		return fixture(r, "application/vnd.apple.mpegurl", "#EXTM3U\n#EXTINF:5,\nclip.ts\n#EXT-X-ENDLIST\n"), nil
	})
	session := youtubeSession{cookie: "desktop=1", mobileCookie: "mobile=1", agent: "webview"}
	local, err := startPlayback(ctx, tr, "https://youtu.be/"+sampleID, session)
	if err != nil || local == "" || len(steps) != 0 {
		t.Fatalf("mobile playback: %v, %d requests missing", err, len(steps))
	}
}

func TestWatchMobileOnlySession(t *testing.T) {
	tr := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != "https://m.youtube.com/watch?v="+sampleID || r.Header.Get("Cookie") != "mobile=1" {
			t.Fatal("did not use mobile web session")
		}
		res := fixture(r, "text/html", "")
		res.StatusCode = 303
		res.Header.Set("Location", "https://accounts.google.com/ServiceLogin")
		return res, nil
	})
	_, _, err := resolveYouTube(context.Background(), &http.Client{Transport: tr}, sampleID, youtubeSession{mobileCookie: "mobile=1"})
	if err != errYouTubeLogin {
		t.Fatalf("expected login prompt, got %v", err)
	}
}

func TestWatchRedirectLoop(t *testing.T) {
	calls := 0
	tr := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls > 4 {
			t.Fatal("redirect loop")
		}
		host := "m.youtube.com"
		if r.URL.Host == host {
			if r.Header.Get("Cookie") != "" {
				t.Fatal("desktop cookie sent to mobile host")
			}
			host = "www.youtube.com"
		}
		res := fixture(r, "text/html", "")
		res.StatusCode = 307
		res.Header.Set("Location", "https://"+host+"/watch?v="+sampleID)
		return res, nil
	})
	_, err := watchPlayer(context.Background(), tr, sampleID, youtubeSession{cookie: "desktop=1"})
	if err != errVideoRedirect || calls != 4 {
		t.Fatalf("got %v after %d requests", err, calls)
	}
}

func TestWatchErrors(t *testing.T) {
	tr := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return nil, context.DeadlineExceeded
	})
	if _, err := watchPlayer(context.Background(), tr, sampleID, youtubeSession{}); err != errVideoTimeout {
		t.Fatalf("expected timeout, got %v", err)
	}
	tr = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return fixture(r, "text/html", "<html>no player</html>"), nil
	})
	if _, err := watchPlayer(context.Background(), tr, sampleID, youtubeSession{}); err != errVideoPage {
		t.Fatalf("expected missing player data, got %v", err)
	}
	res := fixture(nil, "text/html", "private response")
	res.StatusCode = 403
	if _, err := readPlayerResponse(res); err == nil || !strings.Contains(err.Error(), "HTTP 403") || strings.Contains(err.Error(), "private") {
		t.Fatalf("expected status without response details, got %v", err)
	}
}

func TestWatchNeverForwardsSession(t *testing.T) {
	for _, tc := range []struct {
		location string
		want     error
	}{
		{"https://accounts.google.com/ServiceLogin", errYouTubeLogin},
		{"https://consent.youtube.com/", errYouTubeLogin},
		{"/supported_browsers?next_url=%2Fwatch", errVideoBrowser},
		{"https://sub.www.youtube.com/other", errVideoRedirect},
		{"https://googlevideo.com/video", errVideoRedirect},
		{"https://www.youtube.com:8443/other", errVideoRedirect},
		{"http://www.youtube.com/other", errVideoRedirect},
		{"https://m.youtube.com/watch?v=01234567890", errVideoRedirect},
		{"/watch?v=" + sampleID + "&v=01234567890", errVideoRedirect},
		{"https://m.youtube.com.evil.example/watch?v=" + sampleID, errVideoRedirect},
		{"https://m.youtube.com:8443/watch?v=" + sampleID, errVideoRedirect},
		{"https://user@m.youtube.com/watch?v=" + sampleID, errVideoRedirect},
		{"http://m.youtube.com/watch?v=" + sampleID, errVideoRedirect},
		{"https://m.youtube.com/other?v=" + sampleID, errVideoRedirect},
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
		{`{"videoDetails":{"videoId":"abcdefghI_0"},"playabilityStatus":{"status":"OK"},"streamingData":{"formats":[{"signatureCipher":"unavailable"}]}}`, errVideoAddress},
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

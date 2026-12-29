package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestQualityHLS(t *testing.T) {
	const master = `#EXTM3U
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="en",URI="audio.m3u8"
#EXT-X-STREAM-INF:BANDWIDTH=900000,RESOLUTION=640x360,AUDIO="en"
low.m3u8
#EXT-X-STREAM-INF:RESOLUTION=1280x720,CODECS="avc1,mp4a",BANDWIDTH=2000000,AUDIO="en"
high.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=3000000,RESOLUTION=1280x720
high2.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=123456
other.m3u8
`
	var changed atomic.Bool
	tr := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Cookie") != "" || r.URL.Host != "manifest.googlevideo.com" {
			t.Errorf("unexpected request %v", r.URL)
		}
		body := master
		switch r.URL.Path {
		case "/master/index.m3u8":
			if changed.Load() {
				body = strings.ReplaceAll(master, "1280x720", "1920x1080")
			}
		case "/master/audio.m3u8", "/master/low.m3u8":
			body = "#EXTM3U\n#EXTINF:10,\nclip.ts\n#EXT-X-ENDLIST\n"
		default:
			t.Errorf("unexpected rendition %v", r.URL)
		}
		return fixture(r, "application/x-mpegurl", body), nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var options playbackOptions
	auto, err := preparePlayback(ctx, tr, "https://youtu.be/"+sampleID, youtubeSession{snapshot: sampleStream}, &options)
	if err != nil {
		t.Fatal(err)
	}
	levels := options.Qualities
	if len(levels) != 2 || levels[360] == "" || levels[720] == "" {
		t.Fatal(levels)
	}
	for _, url := range levels {
		if !strings.HasPrefix(url, auto[:strings.LastIndex(auto, "/")+1]) {
			t.Fatal(url)
		}
	}
	full := playGet(t, auto, "", 200)
	low := playGet(t, levels[360], "", 200)
	if strings.Contains(low, "googlevideo") || strings.Count(low, "#EXT-X-STREAM-INF:") != 1 || !strings.Contains(low, "640x360") {
		t.Fatal(low)
	}
	audio := uriAttr.FindStringSubmatch(low)
	if len(audio) != 2 {
		t.Fatal(low)
	}
	lines := strings.Split(strings.TrimSpace(low), "\n")
	for _, url := range []string{audio[1], lines[len(lines)-1]} {
		playGet(t, url, "", 200)
	}
	high := playGet(t, levels[720], "", 200)
	if strings.Count(high, "#EXT-X-STREAM-INF:") != 2 || strings.Contains(high, "640x360") {
		t.Fatal(high)
	}
	if playGet(t, auto, "", 200) != full || strings.Count(full, "#EXT-X-STREAM-INF:") != 4 {
		t.Fatal("changed auto master")
	}
	changed.Store(true)
	playGet(t, levels[720], "", 502)
	playGet(t, levels[360]+"?height=720", "", 404)
}

func TestQualityMP4(t *testing.T) {
	var player playerData
	player.VideoDetails.VideoID = sampleID
	player.PlayabilityStatus.Status = "OK"
	const muxed = "video/mp4; codecs=avc1, mp4a"
	player.StreamingData.Formats = []playerFormat{
		{URL: "https://r1.googlevideo.com/low", Height: 360, MimeType: muxed},
		{URL: "https://r1.googlevideo.com/high", Height: 720, MimeType: muxed},
		{URL: "https://r1.googlevideo.com/silent", Height: 1080, MimeType: "video/mp4; codecs=avc1"},
		{URL: "https://r1.googlevideo.com/large", Height: 2160, MimeType: muxed},
		{URL: "https://example.invalid/other", Height: 480, MimeType: muxed},
	}
	snapshot, _ := json.Marshal(player)
	tr := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "r1.googlevideo.com" || r.Header.Get("Cookie") != "" {
			t.Errorf("unexpected request %v", r.URL)
		}
		return fixture(r, "video/mp4", "0000ftypisom"+r.URL.Path), nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var options playbackOptions
	auto, err := preparePlayback(ctx, tr, "https://youtu.be/"+sampleID, youtubeSession{snapshot: string(snapshot)}, &options)
	if err != nil {
		t.Fatal(err)
	}
	if len(options.Qualities) != 2 || auto != options.Qualities[720] {
		t.Fatal(options)
	}
	if !strings.HasSuffix(playGet(t, options.Qualities[360], "", 200), "/low") || !strings.HasSuffix(playGet(t, auto, "", 200), "/high") {
		t.Fatal("wrong MP4 quality")
	}
}

const lowOnly = `{"videoDetails":{"videoId":"abcdefghI_0"},"playabilityStatus":{"status":"OK"},"streamingData":{"formats":[{"url":"https://r1.googlevideo.com/low","height":360,"mimeType":"video/mp4; codecs=avc1, mp4a"}]}}`

// Mobile watch pages initialize the global to null in a separate script
// before assigning the actual response. Reproduce the ordering without
// retaining any real user, page or media identifiers.
const mobilePlaceholder = `<script nonce="one">var ytInitialPlayerResponse = null;//# sourceURL=bootstrap
</script>`

func TestMobilePlayerPlaceholder(t *testing.T) {
	// A placeholder alone is not an initial response. A later successful
	// assignment must not override an explicit refusal or mismatched ID.
	if start, end := initialPlayerRange([]byte(mobilePlaceholder)); start != 0 || end != 0 {
		t.Fatal("selected a null assignment")
	}
	denied := mobilePlaceholder + `<script>var ytInitialPlayerResponse = ` + verificationReply + `;</script>`
	page := []byte(denied + `<script>var ytInitialPlayerResponse = ` + sampleStream + `;</script>`)
	start, end := initialPlayerRange(page)
	if _, err := videoSources(page[start:end], sampleID); err != errYouTubeLogin {
		t.Fatalf("ignored first player response: %v", err)
	}
	// The same locator is also used during HTML filtering. Preserve the
	// first script and the code following the player assignment byte-for-byte.
	prefix := mobilePlaceholder + `<script nonce="two">var ytInitialPlayerResponse = `
	suffix := `;window.test=1;</script>`
	cleaned := string(filterPlayerHTML([]byte(prefix + sampleStream + suffix)))
	if !strings.HasPrefix(cleaned, prefix) || !strings.HasSuffix(cleaned, suffix) || strings.Contains(cleaned, "playerAds") || !strings.Contains(cleaned, "hlsManifestUrl") {
		t.Fatal("wrong player range")
	}
}

func TestStreamHDDiscovery(t *testing.T) {
	for _, test := range []struct {
		name, watch, public string
		wantHD              bool
	}{
		{"watch-master", sampleStream, "", true},
		{"public-master", lowOnly, sampleStream, true},
		{"no-HD", lowOnly, lowOnly, false},
		{"login", verificationReply, "", false},
		{"restricted", `{"playabilityStatus":{"status":"UNPLAYABLE"}}`, "", false},
		{"wrong-video", strings.Replace(sampleStream, sampleID, "01234567890", 1), "", false},
		{"public-denial", lowOnly, verificationReply, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var watch, api atomic.Int32
			session := youtubeSession{snapshot: lowOnly, agent: "browser"}
			if test.public == "" {
				session.cookie = "test=1"
			}
			tr := roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != "/watch" && r.Header.Get("Cookie") != "" {
					t.Error("session on non-watch request")
				}
				switch r.URL.Host + r.URL.Path {
				case "r1.googlevideo.com/low":
					if r.UserAgent() != "browser" {
						t.Error("changed original player identity")
					}
					return fixture(r, "video/mp4", "0000ftypisomlow"), nil
				case "www.youtube.com/watch":
					watch.Add(1)
					if r.Header.Get("Cookie") != session.cookie || r.UserAgent() != "browser" {
						t.Error("wrong web session")
					}
					return fixture(r, "text/html", mobilePlaceholder+`<script nonce="two">var ytInitialPlayerResponse = `+test.watch+`;</script>`), nil
				case "www.youtube.com/youtubei/v1/player":
					api.Add(1)
					if test.public == "" || r.UserAgent() != iosUA {
						t.Error("unexpected public query")
					}
					return fixture(r, "application/json", test.public), nil
				case "manifest.googlevideo.com/master/index.m3u8":
					ua := "browser"
					if test.public != "" {
						ua = iosUA
					}
					if r.UserAgent() != ua {
						t.Error("wrong media client")
					}
					return fixture(r, "application/x-mpegurl", "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=500000,RESOLUTION=640x360\n360.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=2000000,RESOLUTION=1280x720\n720.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=4000000,RESOLUTION=1920x1080\n1080.m3u8\n"), nil
				default:
					t.Errorf("unexpected upstream: %s", r.URL)
					return nil, errStream
				}
			})
			var opts playbackOptions
			local, err := preparePlayback(ctx, tr, "https://youtu.be/"+sampleID, session, &opts)
			if err != nil || !opts.Search || opts.search == nil || opts.Qualities[360] != local || watch.Load() != 0 {
				t.Fatal("missing initial SD stream", err)
			}
			update := opts.search(session)
			if watch.Load() != 1 || (api.Load() == 1) != (test.public != "") || hasHD(update.Qualities) != test.wantHD || update.Qualities[360] != "" {
				t.Fatal(update, watch.Load(), api.Load())
			}
			if test.wantHD {
				for _, height := range []int{720, 1080} {
					body := playGet(t, update.Qualities[height], "", 200)
					if strings.Contains(body, "googlevideo") || strings.Contains(body, "640x360") || strings.Count(body, "#EXT-X-STREAM-INF:") != 1 {
						t.Fatal(body)
					}
				}
			} else if update.Note == "" {
				t.Fatal("missing status")
			} else if test.name == "login" && !strings.Contains(update.Note, "观看页：高清查询需要") || test.name == "public-denial" && !strings.Contains(update.Note, "公开播放接口：高清查询需要") {
				t.Fatal("wrong denial source", update.Note)
			}
			if !strings.HasSuffix(playGet(t, local, "", 200), "low") {
				t.Fatal("lost original playback")
			}
		})
	}
}

func TestStreamWebSessionHD(t *testing.T) {
	const hdManifest = "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=2500000,RESOLUTION=1280x720\n720.m3u8\n"
	const missingURL = `{"videoDetails":{"videoId":"abcdefghI_0"},"playabilityStatus":{"status":"OK"},"streamingData":{"adaptiveFormats":[{"height":1080,"mimeType":"video/mp4; codecs=avc1"}]}}`
	for _, tc := range []struct {
		name, live, mobile, desktop, note string
	}{
		{"late-player", sampleStream, "", "", ""},
		{"mobile-session", lowOnly, sampleStream, "", ""},
		{"desktop-session", lowOnly, lowOnly, sampleStream, ""},
		{"safari-hls-without-direct-hd", missingURL, missingURL, strings.Replace(missingURL, `"adaptiveFormats"`, `"hlsManifestUrl":"https://manifest.googlevideo.com/master/index.m3u8","adaptiveFormats"`, 1), ""},
		{"server-adaptive", lowOnly, missingURL, strings.Replace(missingURL, `"adaptiveFormats"`, `"serverAbrStreamingUrl":"https://r1.googlevideo.com/private","adaptiveFormats"`, 1), "SABR"},
		{"signed-formats", lowOnly, missingURL, strings.Replace(missingURL, `"height":1080`, `"height":1080,"signatureCipher":"private"`, 1), "签名"},
		{"desktop-denied", lowOnly, lowOnly, verificationReply, "桌面观看页：高清查询需要"},
		{"mobile-denied", lowOnly, verificationReply, "", "观看页：高清查询需要"},
		{"live-denied", verificationReply, "", "", "当前页面：高清查询需要"},
		{"missing-hd-urls", lowOnly, missingURL, lowOnly, "没有提供可直接播放的高清地址"},
		{"sd-only", lowOnly, lowOnly, lowOnly, "只提供了标清"},
		{"session-cleared", "", "", "", "会话已变化"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			mobile, desktop := 0, 0
			tr := roundTripFunc(func(r *http.Request) (*http.Response, error) {
				desktopPage := r.URL.Host == "www.youtube.com"
				desktopMedia := r.URL.Host == "manifest.googlevideo.com" && tc.desktop != ""
				if desktopPage || desktopMedia {
					if !strings.Contains(r.UserAgent(), "Macintosh") || !strings.Contains(r.UserAgent(), "Safari/") || strings.Contains(r.UserAgent(), "Mobile/") {
						t.Error("requested mobile formats for desktop Safari")
					}
				} else if r.UserAgent() != "webview" {
					t.Error("changed original stream client")
				}
				if r.Method != "GET" {
					t.Error("unexpected method")
				}
				if r.URL.Path != "/watch" && r.Header.Get("Cookie") != "" {
					t.Error("cookie on media request")
				}
				switch r.URL.Host + r.URL.Path {
				case "r1.googlevideo.com/low":
					return fixture(r, "video/mp4", "0000ftypisomlow"), nil
				case "m.youtube.com/watch", "www.youtube.com/watch":
					if r.URL.Query().Get("v") != sampleID {
						t.Error("wrong video")
					}
					response := tc.mobile
					if r.URL.Host == "m.youtube.com" {
						mobile++
						if r.Header.Get("Cookie") != "m=fresh" || r.URL.Query().Has("app") {
							t.Error("wrong mobile request")
						}
					} else {
						desktop++
						if r.Header.Get("Cookie") != "www=fresh" || r.URL.Query().Get("app") != "desktop" {
							t.Error("wrong desktop request")
						}
						response = tc.desktop
					}
					if response == "" {
						t.Error("unexpected followup request")
					}
					return fixture(r, "text/html", mobilePlaceholder+`<script>var ytInitialPlayerResponse = `+response+`;</script>`), nil
				case "manifest.googlevideo.com/master/index.m3u8":
					return fixture(r, "application/x-mpegurl", hdManifest), nil
				default:
					t.Errorf("unexpected API or host: %s", r.URL.Path)
					return nil, errStream
				}
			})
			var opts playbackOptions
			first := youtubeSession{agent: "webview", cookie: "www=stale", mobileCookie: "m=stale", snapshot: lowOnly}
			low, err := preparePlayback(ctx, tr, "https://m.youtube.com/watch?v="+sampleID, first, &opts)
			if err != nil || opts.search == nil {
				t.Fatal(err)
			}
			current := youtubeSession{cookie: "www=fresh", mobileCookie: "m=fresh", snapshot: tc.live}
			if tc.name == "session-cleared" {
				current = youtubeSession{}
			}
			update := opts.search(current)
			if (mobile == 1) != (tc.mobile != "") || (desktop == 1) != (tc.desktop != "") {
				t.Fatalf("watch requests: mobile %d desktop %d", mobile, desktop)
			}
			if tc.note != "" {
				if !strings.Contains(update.Note, tc.note) || len(update.Qualities) > 0 {
					t.Fatal(update)
				}
			} else if url := update.Qualities[720]; url == "" || !strings.Contains(playGet(t, url, "", 200), "1280x720") {
				t.Fatal(update)
			}
			if !strings.HasSuffix(playGet(t, low, "", 200), "low") {
				t.Fatal("SD playback changed")
			}
		})
	}
}

func TestStreamSignedInWithoutWatchCookies(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tr := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "r1.googlevideo.com" || r.URL.Path != "/low" {
			t.Errorf("unexpected anonymous request: %s", r.URL.Path)
			return nil, errStream
		}
		return fixture(r, "video/mp4", "0000ftypisomlow"), nil
	})
	signed := strings.Replace(lowOnly, `{"videoDetails"`, `{"webSignedIn":true,"videoDetails"`, 1)
	for _, snapshots := range [][2]string{{signed, lowOnly}, {lowOnly, signed}} {
		var opts playbackOptions
		_, err := preparePlayback(ctx, tr, "https://youtu.be/"+sampleID, youtubeSession{snapshot: snapshots[0]}, &opts)
		if err != nil || opts.search == nil {
			t.Fatal(err)
		}
		update := opts.search(youtubeSession{snapshot: snapshots[1]})
		if !strings.Contains(update.Note, "未获得观看页会话") {
			t.Fatal(update.Note)
		}
	}
}

// The ordinary player reports HD format metadata and SABR but only a 360p
// direct MP4. Desktop Safari may add HLS without adding any HD MP4 URLs.
func TestStreamSafariSixRenditions(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	const abr = `"serverAbrStreamingUrl":"https://r1.googlevideo.com/abr","adaptiveFormats":[{"height":720},{"height":1080}],`
	web := strings.Replace(lowOnly, `"formats":`, abr+`"formats":`, 1)
	desktop := strings.Replace(web, `"formats":`, `"hlsManifestUrl":"https://manifest.googlevideo.com/api/manifest/hls_variant/example","formats":`, 1)
	levels := []int{144, 240, 360, 480, 720, 1080}
	widths := []int{256, 426, 640, 854, 1280, 1920}
	var master strings.Builder
	master.WriteString("#EXTM3U\n#EXT-X-VERSION:3\n")
	for i, h := range levels {
		fmt.Fprintf(&master, "#EXT-X-STREAM-INF:BANDWIDTH=%d,CODECS=\"avc1.4d401f,mp4a.40.2\",RESOLUTION=%dx%d\nhttps://manifest.googlevideo.com/%d.m3u8\n", h*2000, widths[i], h, h)
	}
	var requests, forbidden atomic.Int32
	tr := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/watch" && r.Header.Get("Cookie") != "" {
			t.Error("cookie on media request")
		}
		switch r.URL.Host + r.URL.Path {
		case "r1.googlevideo.com/low":
			return fixture(r, "video/mp4", "0000ftypisomlow"), nil
		case "www.youtube.com/watch":
			if r.Header.Get("Cookie") != "session=sample" {
				t.Error("missing web session")
			}
			response := web
			if r.URL.Query().Get("app") == "desktop" && r.UserAgent() == desktopSafariUA {
				response = desktop
			}
			return fixture(r, "text/html", mobilePlaceholder+`<script>var ytInitialPlayerResponse = `+response+`;</script>`), nil
		case "manifest.googlevideo.com/api/manifest/hls_variant/example":
			requests.Add(1)
			if r.UserAgent() != desktopSafariUA {
				t.Error("wrong master profile")
			}
			return fixture(r, "application/x-mpegurl", master.String()), nil
		case "manifest.googlevideo.com/720.m3u8", "manifest.googlevideo.com/240.m3u8":
			return fixture(r, "application/x-mpegurl", "#EXTM3U\n#EXTINF:3.003,\nstart.ts\n#EXTINF:3.003,\nhttps://r2.googlevideo.com/denied.ts\n#EXT-X-ENDLIST\n"), nil
		case "r2.googlevideo.com/denied.ts":
			forbidden.Add(1)
			if r.Method != "GET" || r.UserAgent() != desktopSafariUA {
				t.Error("wrong segment probe")
			}
			res := fixture(r, "text/plain", "private response text")
			res.StatusCode = http.StatusForbidden
			return res, nil
		case "manifest.googlevideo.com/clip.ts":
			if r.Method != "GET" || r.UserAgent() != desktopSafariUA {
				t.Error("wrong segment profile")
			}
			return fixture(r, "video/MP2T", "G"+strings.Repeat("-", 187)), nil
		case "manifest.googlevideo.com/1080.m3u8":
			if r.UserAgent() != desktopSafariUA {
				t.Error("wrong rendition profile")
			}
			return fixture(r, "application/x-mpegurl", "#EXTM3U\n#EXTINF:2,\nclip.ts\n#EXT-X-ENDLIST\n"), nil
		default:
			t.Error("unexpected request", r.URL.Path)
			return nil, errStream
		}
	})
	session := youtubeSession{snapshot: web, cookie: "session=sample", agent: "mobile-webview"}
	var opts playbackOptions
	low, err := preparePlayback(ctx, tr, "https://youtu.be/"+sampleID, session, &opts)
	if err != nil || opts.search == nil || len(opts.Qualities) != 1 || opts.Qualities[360] != low {
		t.Fatal("missing initial SD", err)
	}
	update := opts.search(session)
	if len(update.Qualities) != 5 || update.Qualities[360] != "" {
		t.Fatal(update)
	}
	for _, h := range levels {
		if h != 360 && update.Qualities[h] == "" {
			t.Errorf("missing %dp", h)
		}
	}
	if opts.check == nil {
		t.Fatal("no quality check")
	}
	for _, h := range []int{720, 240} {
		err := opts.check(h, 3.5)
		if err == nil || !strings.Contains(err.Error(), "视频分片（HTTP 403）") || strings.Contains(err.Error(), "private") {
			t.Fatalf("%dp: %v", h, err)
		}
		if !strings.HasSuffix(playGet(t, low, "", 200), "low") {
			t.Fatal("checking blocked rendition interrupted original stream")
		}
	}
	if forbidden.Load() != 2 {
		t.Fatal("retried denied segment")
	}
	if err := opts.check(1080, 1.0); err != nil {
		t.Fatal(err)
	}
	if err := opts.check(360, 1.0); err != nil {
		t.Fatal(err)
	}
	if err := opts.check(999, 1.0); err == nil {
		t.Fatal("accepted unregistered height")
	}
	selected := playGet(t, update.Qualities[1080], "", 200)
	if requests.Load() != 1 || strings.Count(selected, "#EXT-X-STREAM-INF:") != 1 || !strings.Contains(selected, "1920x1080") || strings.Contains(selected, "googlevideo") {
		t.Fatal("bad cached master", selected, requests.Load())
	}
	lines := strings.Split(strings.TrimSpace(selected), "\n")
	playGet(t, lines[len(lines)-1], "", 200)
	if !strings.Contains(playGet(t, update.Qualities[720], "", 200), "1280x720") {
		t.Fatal("wrong refreshed variant")
	}
	if !strings.HasSuffix(playGet(t, low, "", 200), "low") {
		t.Fatal("lost SD fallback")
	}
}

func TestQualitySegmentPosition(t *testing.T) {
	playlist := []byte("#EXTM3U\n#EXT-X-TARGETDURATION:6\n#EXTINF:3.003,\nfirst.ts\n#EXTINF:1.125,\nsecond.ts\n#EXTINF:5.500,\nlast.ts\n#EXT-X-ENDLIST\n")
	for at, want := range map[float64]string{0: "first.ts", 3: "first.ts", 3.003: "second.ts", 4.12: "second.ts", 4.13: "last.ts", 30: "last.ts"} {
		if got := segmentAt(playlist, at); got != want {
			t.Errorf("at %v: %s != %s", at, got, want)
		}
	}
}

func TestStreamQualityCheckFailures(t *testing.T) {
	for _, tc := range []struct{ kind, body string }{
		{"text/html", strings.Repeat("<html>", 120)},
		{"video/mp2t", ""},
		{"video/mp2t", strings.Repeat("bad", 120)},
		{"application/octet-stream", strings.Repeat("#EXTM3U\n", 120)},
	} {
		ctx, cancel := context.WithCancel(context.Background())
		tr := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/master/index.m3u8":
				return fixture(r, "application/vnd.apple.mpegurl", "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=2000000,RESOLUTION=1280x720\n720.m3u8\n"), nil
			case "/master/720.m3u8":
				return fixture(r, "application/vnd.apple.mpegurl", "#EXTM3U\n#EXTINF:3,\nvideo.ts\n#EXT-X-ENDLIST\n"), nil
			case "/master/video.ts":
				return fixture(r, tc.kind, tc.body), nil
			default:
				t.Error("unexpected request")
				return nil, errStream
			}
		})
		var options playbackOptions
		_, err := preparePlayback(ctx, tr, "https://youtu.be/"+sampleID, youtubeSession{snapshot: sampleStream}, &options)
		if err != nil || options.check == nil {
			cancel()
			t.Fatal(err)
		}
		if err = options.check(720, 0); err == nil {
			cancel()
			t.Fatal("invalid segment accepted")
		}
		cancel()
		if err = options.check(720, 0); err == nil {
			t.Fatal("cancelled playback accepted")
		}
	}
}

// A resolved 360p MP4 can coexist with an unusable higher MP4 in the
// same response. Do not discard it or start another watch session.
func TestStreamFallbackTo360(t *testing.T) {
	const high = `{"url":"https://r1.googlevideo.com/high","height":720,"mimeType":"video/mp4; codecs=avc1, mp4a"}`
	snapshot := strings.Replace(lowOnly, `]}}`, `,`+high+`]}}`, 1)
	snapshot = strings.Replace(snapshot, `"formats":`, `"hlsManifestUrl":"https://manifest.googlevideo.com/bad.m3u8","formats":`, 1)
	var probes []string
	tr := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/fresh" {
			return fixture(r, "video/mp4", "0000ftypisomfresh"), nil
		}
		probes = append(probes, r.URL.Path)
		switch r.URL.Path {
		case "/watch":
			fresh := strings.Replace(lowOnly, "/low", "/fresh", 1)
			fresh = strings.Replace(fresh, "360", "720", 1)
			return fixture(r, "text/html", `<script>var ytInitialPlayerResponse = `+fresh+`;</script>`), nil
		case "/bad.m3u8", "/high":
			return fixture(r, "text/html", "not media"), nil
		case "/low":
			if r.Header.Get("Range") != "bytes=0-15" || r.UserAgent() != "browser" || r.Header.Get("Cookie") != "" {
				t.Error("wrong MP4 probe headers")
			}
			return fixture(r, "video/mp4", "0000ftypisomlow"), nil
		default:
			t.Errorf("unnecessary request: %s", r.URL.Path)
			return nil, errStream
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var opts playbackOptions
	local, err := preparePlayback(ctx, tr, "https://youtu.be/"+sampleID, youtubeSession{snapshot: snapshot, agent: "browser"}, &opts)
	if err != nil || local == "" || local != opts.Qualities[360] || opts.Qualities[720] != "" || !opts.Search {
		t.Fatalf("expected 360p and background HD discovery, got %v, %v", opts.Qualities, err)
	}
	if strings.Join(probes, ",") != "/bad.m3u8,/high,/low" {
		t.Fatal(probes)
	}
	// HD discovery may see the same snapshot again. A new URL for the
	// same height is welcome; the already failed one is not.
	update := opts.search(youtubeSession{snapshot: snapshot})
	if update.Qualities[720] == "" || strings.Join(probes[3:], ",") != "/watch" {
		t.Fatalf("expected fresh HD source, got %v after %v", update, probes)
	}
	if !strings.HasSuffix(playGet(t, update.Qualities[720], "", 200), "fresh") {
		t.Fatal("offered the failed HD source again")
	}
}

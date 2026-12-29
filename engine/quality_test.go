package main

import (
	"context"
	"encoding/json"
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
					if r.Header.Get("Cookie") != "test=1" || r.UserAgent() != "browser" {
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
			local, err := preparePlayback(ctx, tr, "https://youtu.be/"+sampleID, youtubeSession{snapshot: lowOnly, agent: "browser", cookie: "test=1"}, &opts)
			if err != nil || !opts.Search || opts.search == nil || opts.Qualities[360] != local || watch.Load() != 0 {
				t.Fatal("missing initial SD stream", err)
			}
			update := opts.search()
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

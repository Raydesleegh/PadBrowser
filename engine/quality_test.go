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

package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

const sampleID = "abcdefghI_0"
const sampleStream = `{"videoDetails":{"videoId":"abcdefghI_0"},"playabilityStatus":{"status":"OK"},"playerAds":[{"url":"https://ads.invalid/preroll"}],"streamingData":{"hlsManifestUrl":"https://manifest.googlevideo.com/master/index.m3u8"}}`

func TestVideoSources(t *testing.T) {
	for _, link := range []string{"https://youtu.be/", "https://www.youtube.com/watch?v=", "https://m.youtube.com/shorts/", "https://youtube-nocookie.com/embed/", "https://youtube.com/live/"} {
		u, _ := url.Parse(link + sampleID + "#section")
		if youtubeID(u) != sampleID {
			t.Error(link)
		}
	}
	for _, link := range []string{"https://notyoutube.com/watch?v=" + sampleID, "https://youtu.be.example.com/" + sampleID, "https://youtube.com/watch?v=bad", "https://example.com/"} {
		u, _ := url.Parse(link)
		if youtubeID(u) != "" {
			t.Error(link)
		}
	}
	for _, bad := range []string{strings.Replace(sampleStream, "OK", "LOGIN_REQUIRED", 1), strings.Replace(sampleStream, sampleID, "01234567890", 1), strings.Replace(sampleStream, "googlevideo.com", "googlevideo.com.invalid", 1), strings.Replace(sampleStream, "hlsManifestUrl", "signatureCipher", 1)} {
		if sources, _ := videoSources([]byte(bad), sampleID); len(sources) != 0 {
			t.Error("unexpected video selected")
		}
	}
	tr := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method == "POST" {
			return fixture(r, "application/json", "{}"), nil
		}
		if r.URL.Host == "manifest.googlevideo.com" {
			denied := fixture(r, "text/html", "denied")
			denied.StatusCode = 403
			return denied, nil
		}
		if r.URL.Host == "r1.googlevideo.com" {
			if r.Header.Get("Range") != "bytes=0-15" {
				t.Error("probe did not request range")
			}
			return fixture(r, "video/mp4", "0000ftypisom"), nil
		}
		const html = `<script>var ytInitialPlayerResponse = {"videoDetails":{"videoId":"abcdefghI_0"},"playabilityStatus":{"status":"OK"},"streamingData":{"hlsManifestUrl":"https://manifest.googlevideo.com/denied","formats":[{"height":720,"url":"https://r1.googlevideo.com/silent","mimeType":"video/mp4; codecs=avc1"},{"height":360,"url":"https://r1.googlevideo.com/ok","mimeType":"video/mp4; codecs=avc1, mp4a"}]}};</script>`
		return fixture(r, "text/html", html), nil
	})
	src, _, err := resolveYouTube(context.Background(), &http.Client{Transport: tr}, sampleID, youtubeSession{})
	if err != nil || src.hls || src.address != "https://r1.googlevideo.com/ok" {
		t.Fatal(src, err)
	}
}

func playGet(t *testing.T, local, seek string, status int) string {
	t.Helper()
	r, err := http.NewRequest("GET", local, nil)
	if err != nil || r.URL.Hostname() != "127.0.0.1" {
		t.Fatal("unexpected native URL", local)
	}
	if seek != "" {
		r.Header.Set("Range", seek)
	}
	r.Header.Set("Cookie", "not-for-upstream=true")
	res, err := (&http.Client{Timeout: 5 * time.Second}).Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != status {
		t.Fatalf("response %v %v", res.Status, err)
	}
	return string(data)
}

func TestYouTubeStream(t *testing.T) {
	tr := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Cookie") != "" || r.UserAgent() != iosUA {
			t.Error("unexpected header")
		}
		switch r.URL.Host + r.URL.Path {
		case "www.youtube.com/youtubei/v1/player":
			b, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(b), sampleID) {
				t.Error("wrong video")
			}
			return fixture(r, "application/json", sampleStream), nil
		case "manifest.googlevideo.com/master/index.m3u8":
			return fixture(r, "application/x-mpegurl", `#EXTM3U
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="a",URI="audio.m3u8"
#EXT-X-STREAM-INF:BANDWIDTH=800000,AUDIO="a"
video.m3u8
`), nil
		case "manifest.googlevideo.com/master/video.m3u8":
			return fixture(r, "application/x-mpegurl", `#EXTM3U
#EXT-X-MAP:URI="init.mp4"
#EXT-X-DATERANGE:ID="ad",X-ASSET-URI="https://ads.invalid/ad.m3u8"
#EXT-X-CUE-OUT:15
#EXTINF:15,
https://ads.invalid/preroll.ts
#EXT-X-CUE-IN
#EXTINF:10,
https://rr1.googlevideo.com/segment.ts?token=sample
#EXT-X-ENDLIST
`), nil
		case "rr1.googlevideo.com/segment.ts":
			if r.URL.RawQuery != "token=sample" {
				t.Error("lost signed query")
			}
			return fixture(r, "video/mp2t", "content"), nil
		default:
			t.Error("unexpected upstream request", r.URL)
			return nil, errStream
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	local, err := startPlayback(ctx, tr, "https://youtu.be/"+sampleID, youtubeSession{})
	if err != nil {
		t.Fatal(err)
	}
	master := playGet(t, local, "", 200)
	if strings.Contains(master, "googlevideo") || !strings.Contains(master, `URI="http://127.0.0.1:`) {
		t.Fatal(master)
	}
	lines := strings.Split(strings.TrimSpace(master), "\n")
	playlist := playGet(t, lines[len(lines)-1], "", 200)
	if strings.Contains(playlist, "googlevideo") || strings.Contains(playlist, "ads.invalid") || strings.Contains(playlist, "CUE-") || !strings.Contains(playlist, `#EXT-X-MAP:URI="http://127.0.0.1:`) {
		t.Fatal(playlist)
	}
	lines = strings.Split(strings.TrimSpace(playlist), "\n")
	if body := playGet(t, lines[len(lines)-2], "", 200); body != "content" {
		t.Fatal(body)
	}
}

func TestPlaybackRangeAndStop(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" {
			t.Error("cookie forwarded")
		}
		switch r.URL.Path {
		case "/movie.mp4":
			http.ServeContent(w, r, "movie.mp4", time.Time{}, strings.NewReader("abcdefghijk"))
		case "/fake.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			io.WriteString(w, "#EXTM3U\nhttps://example.com/ad.ts\n")
		case "/redirect.mp4":
			http.Redirect(w, r, "https://doubleclick.net/ad.mp4", 302)
		}
	}))
	defer upstream.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start := func(name string) string {
		local, err := startPlayback(ctx, upstream.Client().Transport, upstream.URL+name, youtubeSession{})
		if err != nil {
			t.Fatal(err)
		}
		return local
	}
	local := start("/movie.mp4")
	if got := playGet(t, local, "bytes=2-5", 206); got != "cdef" {
		t.Fatal(got)
	}
	playGet(t, local+"?url=https://example.com", "", 404)
	playGet(t, local+"x", "", 404)
	playGet(t, start("/fake.mp4"), "", 502)
	playGet(t, start("/redirect.mp4"), "", 502)
	cancel()
	client := http.Client{Timeout: time.Second}
	for i := 0; i < 50; i++ {
		res, err := client.Get(local)
		if err != nil {
			return
		}
		res.Body.Close()
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("loopback listener still responding after cancellation")
}

func TestPlaylistRestrictions(t *testing.T) {
	base, _ := url.Parse("https://example.com/dir/main.m3u8")
	for _, body := range []string{"not HLS", "#EXTM3U\nfile:///test.ts", "#EXTM3U\nhttp://example.com/segment.ts", "#EXTM3U\n#EXT-X-KEY:METHOD=AES-128,URI=\"key\"", "#EXTM3U\n#EXT-X-MAP:URI=\"foo\",URI=\"https://example.com\"", "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=22\n", "#EXTM3U\n#EXT-X-MEDIA:URI=bad"} {
		p := &playback{}
		if _, err := p.playlist(base, strings.NewReader(body)); err == nil {
			t.Error("accepted", body)
		}
	}
}

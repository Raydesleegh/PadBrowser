package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestInlineWatchPlayback(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tr := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "manifest.googlevideo.com" {
			if r.Header.Get("Cookie") != "" {
				t.Fatal("cookie on media")
			}
			return fixture(r, "application/vnd.apple.mpegurl", "#EXTM3U\n#EXTINF:3,\nclip.ts\n#EXT-X-ENDLIST\n"), nil
		}
		if r.Method != "GET" || r.URL.Path != "/watch" {
			t.Fatal("unexpected upstream")
		}
		res := fixture(r, "text/html", "<html></html>")
		res.Header.Set("Content-Security-Policy", "script-src 'self'")
		return res, nil
	})
	local, err := startPlayback(ctx, tr, "https://youtu.be/"+sampleID, youtubeSession{cookie: "private=1", snapshot: sampleStream})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(playGet(t, local, "", 200), "#EXTM3U") {
		t.Fatal("missing playlist")
	}
	playGet(t, local+".unknown", "", 404)
	// Even during playback the page must not receive the relay URL or media permissions.
	for _, host := range []string{"www.youtube.com", "m.youtube.com"} {
		res, _ := fetch(ctx, tr, "GET", "https://"+host+"/watch?v="+sampleID, nil, nil, true)
		csp := res.Headers["Content-Security-Policy"]
		if !strings.Contains(csp, "script-src 'self'") || !strings.Contains(csp, "media-src 'none'") || strings.Contains(csp, "127.0.0.1") {
			t.Errorf("%s: %s", host, csp)
		}
	}
}

func TestAdaptiveIndex(t *testing.T) {
	box := make([]byte, 44)
	be := binary.BigEndian
	be.PutUint32(box, 44)
	copy(box[4:], "sidx")
	be.PutUint32(box[16:], 1000)
	be.PutUint32(box[24:], 5)
	be.PutUint16(box[30:], 1)
	be.PutUint32(box[32:], 123)
	be.PutUint32(box[36:], 2500)
	p, err := indexPlaylist(box, 100, 144, "local.mp4")
	if err != nil || !strings.Contains(string(p), "#EXT-X-BYTERANGE:123@149") || !strings.Contains(string(p), "#EXT-X-TARGETDURATION:3") {
		t.Fatal(string(p), err)
	}
	for _, idx := range []int{3, 4, 8, 16, 31, 32} {
		bad := bytes.Clone(box)
		bad[idx] = 255
		if idx == 16 {
			be.PutUint32(bad[16:], 0)
		}
		if _, err := indexPlaylist(bad, 100, 144, "local.mp4"); err == nil {
			t.Fatalf("accepted invalid index at %d", idx)
		}
	}
}

func TestStreamDecodeAdaptive(t *testing.T) {
	if os.Getenv("PADBROWSER_MEDIA_TEST") != "1" {
		t.Skip("requires FFmpeg")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	dir := t.TempDir()
	run := func(tool string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, tool, args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v %s", tool, err, out)
		}
		return string(out)
	}
	var player playerData
	player.VideoDetails.VideoID = sampleID
	player.PlayabilityStatus.Status = "OK"
	files := map[string][]byte{}
	for name, input := range map[string]string{"low": "testsrc2=size=128x72:rate=10", "video": "testsrc2=size=1280x720:rate=10", "audio": "anullsrc=r=44100:cl=stereo"} {
		run("ffmpeg", "-v", "error", "-f", "lavfi", "-i", input, "-t", "3", "-c:v", "libx264", "-g", "10", "-c:a", "aac", "-movflags", "+frag_keyframe+empty_moov+default_base_moof+global_sidx", "-frag_duration", "1000000", name+".mp4")
		b, err := os.ReadFile(filepath.Join(dir, name+".mp4"))
		if err != nil {
			t.Fatal(err)
		}
		files["/"+name] = b
		idx := bytes.Index(b, []byte("sidx")) - 4
		if idx < 8 {
			t.Fatal("no sidx")
		}
		f := playerFormat{URL: "https://r1.googlevideo.com/" + name, MimeType: "audio/mp4; codecs=mp4a.40.2"}
		if name != "audio" {
			f.MimeType = "video/mp4; codecs=avc1"
			f.Height = 720
			if name == "low" {
				f.Height = 72
			}
		}
		f.InitRange.Start = "0"
		f.InitRange.End = fmt.Sprint(idx - 1)
		f.IndexRange.Start = fmt.Sprint(idx)
		f.IndexRange.End = fmt.Sprint(idx + int(binary.BigEndian.Uint32(b[idx:])) - 1)
		player.StreamingData.AdaptiveFormats = append(player.StreamingData.AdaptiveFormats, f)
	}
	var lowRequests atomic.Int32
	tr := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/low" {
			lowRequests.Add(1)
		}
		b := files[r.URL.Path]
		if b == nil || r.URL.Host != "r1.googlevideo.com" || r.Header.Get("Cookie") != "" {
			t.Errorf("unexpected upstream %v", r.URL)
			return nil, errStream
		}
		var start, end int
		if _, err := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &start, &end); err != nil || start < 0 || end >= len(b) || end < start {
			return nil, errStream
		}
		res := fixture(r, "video/mp4", string(b[start:end+1]))
		res.StatusCode = 206
		res.ContentLength = int64(end - start + 1)
		res.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(b)))
		res.Header.Set("Content-Length", fmt.Sprint(res.ContentLength))
		return res, nil
	})
	snapshot, _ := json.Marshal(player)
	var options playbackOptions
	local, err := preparePlayback(ctx, tr, "https://youtu.be/"+sampleID, youtubeSession{snapshot: string(snapshot), cookie: "private=1"}, &options)
	if err != nil {
		t.Fatal(err)
	}
	if options.Search || options.Qualities[720] != local || lowRequests.Load() != 0 {
		t.Fatal("unexpected initial selection", options)
	}
	checkDecode := func(height int, url string) {
		t.Helper()
		out := run("ffprobe", "-v", "error", "-count_frames", "-show_entries", "stream=codec_name,height,nb_read_frames", "-of", "csv=p=0", url)
		if !strings.Contains(out, fmt.Sprintf("h264,%d,30", height)) || !strings.Contains(out, "aac,") || strings.Contains(out, "N/A") {
			t.Fatalf("expected decoded A/V tracks: %s", out)
		}
		t.Log(out)
	}
	checkDecode(720, local)
	checkDecode(72, options.Qualities[72])

	// A selected SD MP4 should not prevent later discovery and playback of
	// a split HD stream, including a separately loaded audio index.
	sd := strings.Replace(lowOnly, "/low", "/selected", 1)
	refresh := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/selected":
			return fixture(r, "video/mp4", "0000ftypisom"), nil
		case "/watch":
			return fixture(r, "text/html", "<script>var ytInitialPlayerResponse = "+string(snapshot)+";</script>"), nil
		default:
			return tr.RoundTrip(r)
		}
	})
	_, err = preparePlayback(ctx, refresh, "https://youtu.be/"+sampleID, youtubeSession{snapshot: sd, cookie: "private=1"}, &options)
	if err != nil || options.search == nil || options.Qualities[360] == "" {
		t.Fatal("missing SD playback", err)
	}
	update := options.search(youtubeSession{cookie: "private=1", snapshot: sd})
	if update.Qualities[720] == "" {
		t.Fatal(update.Note)
	}
	checkDecode(720, update.Qualities[720])
}

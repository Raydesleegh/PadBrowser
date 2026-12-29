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
	"testing"
	"time"
)

func TestWatchPolicy(t *testing.T) {
	ep, err := openEndpoint()
	if err != nil {
		t.Fatal(err)
	}
	defer ep.Close()
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), watchKey{}, watchPolicy{sampleID, ep}))
	defer cancel()
	tr := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "manifest.googlevideo.com" {
			if r.Header.Get("Cookie") != "" {
				t.Fatal("cookie on media")
			}
			return fixture(r, "application/vnd.apple.mpegurl", "#EXTM3U\n#EXTINF:3,\nclip.ts\n#EXT-X-ENDLIST\n"), nil
		}
		if r.Method != "GET" {
			t.Fatal("unexpected anonymous API")
		}
		res := fixture(r, "text/html", "<html></html>")
		res.Header.Set("Content-Security-Policy", "script-src 'self'")
		return res, nil
	})
	for address, want := range map[string]bool{
		"https://www.youtube.com/watch?v=" + sampleID: true, "https://m.youtube.com/watch?v=" + sampleID: true,
		"http://m.youtube.com/watch?v=" + sampleID: false, "https://www.youtube.com:444/watch?v=" + sampleID: false,
		"https://www.youtube.com/watch?v=01234567890": false, "https://example.com/watch?v=" + sampleID: false,
		"https://www.youtube.com/signin": false, "https://www.youtube.com/watch?v=" + sampleID + "&v=01234567890": false,
	} {
		res, _ := fetch(ctx, tr, "GET", address, nil, nil, true)
		if want && res.Headers["Cache-Control"] != "no-store" {
			t.Fatal("cacheable relay document")
		}
		csp := res.Headers["Content-Security-Policy"]
		if !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "media-src "+ep.root+";") != want || strings.Contains(csp, "media-src 'none'") == want {
			t.Errorf("%s: %s", address, csp)
		}
	}
	session := youtubeSession{cookie: "private=1", snapshot: sampleStream, endpoint: ep}
	local, err := startPlayback(ctx, tr, "https://youtu.be/"+sampleID, session)
	if err != nil || !strings.HasPrefix(local, ep.root) || !strings.HasPrefix(playGet(t, local, "", 200), "#EXTM3U") {
		t.Fatalf("wrong relay %q %v", local, err)
	}
	playGet(t, ep.root+"not-registered.mp4", "", 404)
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
	for name, input := range map[string]string{"video": "testsrc2=size=160x90:rate=10", "audio": "anullsrc=r=44100:cl=stereo"} {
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
		if name == "video" {
			f.MimeType = "video/mp4; codecs=avc1"
			f.Height = 90
		}
		f.InitRange.Start = "0"
		f.InitRange.End = fmt.Sprint(idx - 1)
		f.IndexRange.Start = fmt.Sprint(idx)
		f.IndexRange.End = fmt.Sprint(idx + int(binary.BigEndian.Uint32(b[idx:])) - 1)
		player.StreamingData.AdaptiveFormats = append(player.StreamingData.AdaptiveFormats, f)
	}
	tr := roundTripFunc(func(r *http.Request) (*http.Response, error) {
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
	local, err := startPlayback(ctx, tr, "https://youtu.be/"+sampleID, youtubeSession{snapshot: string(snapshot), cookie: "private=1"})
	if err != nil {
		t.Fatal(err)
	}
	out := run("ffprobe", "-v", "error", "-count_frames", "-show_entries", "stream=codec_name,nb_read_frames", "-of", "csv=p=0", local)
	if !strings.Contains(out, "h264,30") || !strings.Contains(out, "aac,") || strings.Contains(out, "N/A") {
		t.Fatalf("expected decoded A/V tracks: %s", out)
	}
	t.Log(out)
}

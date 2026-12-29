package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func postTrack(ctx context.Context, origin, key, kind string, data []byte) (int, []byte) {
	res, body := fetch(ctx, http.DefaultTransport, "POST", origin+socketPath+"media", map[string]string{"Origin": "https://www.youtube.com", "X-Pad-Media": key, "X-Pad-Track": kind}, data, false)
	return res.Status, body
}

func TestWebMediaIsolation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &webInput{ctx: ctx}
	defer s.close()
	first := s.begin(720)
	second := s.begin(1080)
	for _, origin := range []string{"https://www.youtube.com", "http://www.youtube.com", "https://m.youtube.com", "https://invalid.example"} {
		for _, key := range []string{first.Key, second.Key} {
			code, _ := postTrack(ctx, origin, key, "video", []byte{0, 0})
			if (code == 200) != (key == second.Key && origin == "https://www.youtube.com") {
				t.Fatal("unexpected bridge access", code, origin)
			}
		}
	}
	if code, _ := postTrack(ctx, "https://www.youtube.com", second.Key, "video", []byte("bogus media")); code != 422 || s.clock(0) != -2 {
		t.Fatal("accepted malformed media", code)
	}
	target := s.begin(720)
	cancel()
	if code, _ := postTrack(context.Background(), "https://www.youtube.com", target.Key, "audio", []byte{1}); code == 200 {
		t.Fatal("stale input")
	}
}

func TestWebMediaDecode(t *testing.T) {
	if os.Getenv("PADBROWSER_MEDIA_TEST") != "1" {
		t.Skip("set PADBROWSER_MEDIA_TEST=1 for local FFmpeg decoding")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := t.TempDir()
	run := func(name string, args ...string) string {
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
		return string(out)
	}
	tr := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/low" {
			t.Fatal("unexpected upstream", r.URL.Path)
		}
		return fixture(r, "video/mp4", "0000ftypisomlow"), nil
	})
	var options playbackOptions
	local, err := preparePlayback(ctx, tr, "https://youtu.be/"+sampleID, youtubeSession{snapshot: lowOnly}, &options)
	if err != nil || options.web == nil {
		t.Fatal(err)
	}
	input := options.web
	for _, h := range []int{720, 1080} {
		target := input.begin(h)
		if strings.Contains(target.Key, "/") || !strings.HasPrefix(target.URL, local[:strings.LastIndex(local, "/")+1]) {
			t.Fatal("invalid target")
		}
		for _, track := range []string{"video", "audio"} {
			file := track + ".mp4"
			common := []string{"-t", "9", "-movflags", "empty_moov+default_base_moof+frag_keyframe+skip_trailer", "-frag_duration", "3000000", file}
			args := []string{"-v", "error", "-y", "-f", "lavfi", "-i", "sine=frequency=370:sample_rate=44100", "-c:a", "aac"}
			if track == "video" {
				args = []string{"-v", "error", "-y", "-f", "lavfi", "-i", fmt.Sprintf("testsrc2=size=%dx%d:rate=8", h*16/9, h), "-c:v", "libx264", "-threads", "2", "-preset", "ultrafast", "-g", "24", "-pix_fmt", "yuv420p"}
			}
			run("ffmpeg", append(args, common...)...)
			data, err := os.ReadFile(filepath.Join(dir, file))
			if err != nil {
				t.Fatal(err)
			}
			// Split both box headers and payloads arbitrarily like SourceBuffer.
			for _, size := range []int{1, 3, 5, 7, 257, 16384, 32768, 216617} {
				for len(data) > 0 {
					n := min(size, len(data))
					code, reply := postTrack(ctx, "https://www.youtube.com", target.Key, track, data[:n])
					if code != 200 {
						t.Fatalf("%dp %s %d %s", h, track, code, reply)
					}
					var result map[string]float64
					if json.Unmarshal(reply, &result) != nil || result["start"] > result["end"] {
						t.Fatal("invalid range")
					}
					data = data[n:]
					if size != 216617 {
						break
					}
				}
			}
			if track == "video" && input.clock(-1) != -1 {
				t.Fatal("started before audio")
			}
		}
		if ready := input.clock(-1); ready != 0 {
			t.Fatal("wrong clock", ready)
		}
		if code, _ := postTrack(ctx, "https://www.youtube.com", target.Key, "end", nil); code != 200 {
			t.Fatal(code)
		}
		if master := playGet(t, target.URL, "", 200); !strings.Contains(master, "audio.m3u8") || strings.Contains(master, "googlevideo") {
			t.Fatal(master)
		}
		streams := run("ffprobe", "-v", "error", "-count_frames", "-show_entries", "stream=codec_name,height,nb_read_frames", "-of", "csv=p=0", target.URL)
		if !strings.Contains(streams, fmt.Sprintf("h264,%d,72", h)) || !strings.Contains(streams, "aac,") || strings.Contains(streams, "N/A") {
			t.Fatal(streams)
		}
		t.Logf("%dp page -> native relay: %s", h, streams)
		input.close()
		playGet(t, target.URL, "", 404)
	}
}

func TestWebTrackLimits(t *testing.T) {
	var track webTrack
	if track.append([]byte{0, 0, 0, 0, 'm', 'd', 'a', 't'}, true) == nil {
		t.Fatal("zero size")
	}
	track = webTrack{}
	if track.append(bytes.Repeat([]byte("x"), maxWebBox+2<<20), true) == nil {
		t.Fatal("oversize")
	}
}

func TestWebTrackRollingWindow(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &webInput{ctx: ctx}
	defer s.close()
	session := s.begin(720)
	s.video.height = 720
	for n := 0; n < 1000; n++ {
		at := float64(n) * 3
		seg := webFragment{at: at, duration: 3, data: []byte("sample")}
		s.video.segments = append(s.video.segments, seg)
		s.audio.segments = append(s.audio.segments, seg)
		s.clock(at - 8)
		if len(s.video.segments) > 12 || len(s.audio.segments) > 12 {
			t.Fatal("unbounded window")
		}
	}
	if b, _ := s.resource(session.Key + "/video-0.m4s"); b != nil {
		t.Fatal("expired data retained")
	}
	if b, _ := s.resource(session.Key + "/video-999.m4s"); string(b) != "sample" {
		t.Fatal("missing current data")
	}
	s.video.height = 360
	if s.clock(2980) != -3 {
		t.Fatal("wrong resolution accepted")
	}
}

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Optional end-to-end check with real media, no external traffic or media files.
func TestStreamDecode(t *testing.T) {
	if os.Getenv("PADBROWSER_MEDIA_TEST") != "1" {
		t.Skip("set PADBROWSER_MEDIA_TEST=1 to test with FFmpeg and FFprobe")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	dir := t.TempDir()
	run := func(tool string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, tool, args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %s: %v", tool, out, err)
		}
		return strings.TrimSpace(string(out))
	}
	run("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=160x90:rate=10", "-f", "lavfi", "-i", "anullsrc=r=44100:cl=stereo", "-t", "3", "-c:v", "libx264", "-g", "10", "-sc_threshold", "0", "-c:a", "aac", "-movflags", "+faststart", "clip.mp4")
	run("ffmpeg", "-v", "error", "-i", "clip.mp4", "-c", "copy", "-f", "hls", "-hls_time", "1", "-hls_list_size", "0", "clip.m3u8")
	files := http.FileServer(http.Dir(dir))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/clip1.ts":
			t.Error("requested marked ad segment")
		case "/clip.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			w.Write([]byte("#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXTINF:1,\nclip0.ts\n#EXT-X-CUE-OUT:1\n#EXTINF:1,\nclip1.ts\n#EXT-X-CUE-IN\n#EXTINF:1,\nclip2.ts\n#EXT-X-ENDLIST\n"))
			return
		case "/clip.mp4":
			w.Header().Set("Content-Type", "video/mp4")
		default:
			w.Header().Set("Content-Type", "video/mp2t")
		}
		files.ServeHTTP(w, r)
	}))
	defer srv.Close()
	for file, want := range map[string]string{"clip.mp4": "30", "clip.m3u8": "20"} {
		local, err := startPlayback(ctx, srv.Client().Transport, srv.URL+"/"+file, youtubeSession{})
		if err != nil {
			t.Fatal(err)
		}
		frames := run("ffprobe", "-v", "error", "-count_frames", "-select_streams", "v:0", "-show_entries", "stream=nb_read_frames", "-of", "csv=p=0", local)
		if !strings.HasSuffix(frames, want) {
			t.Fatalf("%s: got %q frames; expected %s", file, frames, want)
		}
		t.Logf("%s: %s decoded frames", file, want)
	}
}

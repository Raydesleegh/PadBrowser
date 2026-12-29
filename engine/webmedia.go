package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The page supplies fMP4 bytes, never a URL or a destination. Uploads go to
// an intercepted same-origin endpoint. Only AVKit gets the loopback URL.
var webInputs sync.Map // random, single-playback upload capability -> *webInput

const maxWebBuffer = 24 << 20

type webInput struct {
	ctx          context.Context
	root         string
	mu           sync.Mutex
	key          string
	height       int
	video, audio webTrack
	failed       bool
}

type webTarget struct {
	Key string `json:"key"`
	URL string `json:"url"`
}

func (s *webInput) begin(height int) *webTarget {
	if height < 144 || height > 1080 {
		return nil
	}
	var token [24]byte
	if _, err := rand.Read(token[:]); err != nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		return nil
	}
	s.reset()
	s.key = hex.EncodeToString(token[:])
	s.height = height
	webInputs.Store(s.key, s)
	return &webTarget{s.key, s.root + s.key + "/master.m3u8"}
}
func (s *webInput) reset() {
	if s.key != "" {
		webInputs.Delete(s.key)
	}
	s.key = ""
	s.failed = false
	s.video = webTrack{}
	s.audio = webTrack{}
}
func (s *webInput) close() { s.mu.Lock(); s.reset(); s.mu.Unlock() }

// Return the presentation time of the start of the buffered window. Negative
// values distinguish waiting, invalid media, and a different resolution.
func (s *webInput) clock(seconds float64) float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failed || s.key == "" || s.ctx.Err() != nil {
		return -2
	}
	if s.video.height > 0 && s.video.height != s.height {
		return -3
	}
	if seconds >= 0 && !math.IsNaN(seconds) && !math.IsInf(seconds, 0) {
		s.video.trim(seconds)
		s.audio.trim(seconds)
	}
	va, vb := s.video.span()
	aa, ab := s.audio.span()
	first, last := math.Max(va, aa), math.Min(vb, ab)
	if last <= first || (last-first < 6 && !(s.audio.ended && s.video.ended)) {
		return -1
	}
	return math.Min(va, aa)
}

func (s *webInput) buffered() int {
	total := 0
	for _, t := range []*webTrack{&s.video, &s.audio} {
		total += cap(t.init) + cap(t.prefix) + cap(t.pending)
		for _, f := range t.segments {
			total += len(f.data)
		}
	}
	return total
}

func webMediaRequest(r *http.Request, body []byte) (response, []byte) {
	origin := "https://" + r.URL.Host
	key, kind := r.Header.Get("X-Pad-Media"), r.Header.Get("X-Pad-Track")
	if r.Method != "POST" || r.URL.Scheme != "https" || (r.URL.Host != "www.youtube.com" && r.URL.Host != "m.youtube.com") ||
		r.URL.RawQuery != "" || len(key) != 48 || len(body) > 1<<20 ||
		(r.Header.Get("Origin") != "" && r.Header.Get("Origin") != origin) ||
		(kind != "video" && kind != "audio" && kind != "end") {
		return socketReply(403, nil)
	}
	value, ok := webInputs.Load(key)
	if !ok {
		return socketReply(410, nil)
	}
	s := value.(*webInput)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.key != key || s.ctx.Err() != nil || s.failed {
		return socketReply(410, nil)
	}
	if kind == "end" {
		s.video.ended = true
		s.audio.ended = true
		return socketReply(200, nil)
	}
	t := &s.audio
	if kind == "video" {
		t = &s.video
	}
	if t.append(body, kind == "video") != nil || s.buffered() > maxWebBuffer || len(t.segments) > 128 {
		s.failed = true
		return socketReply(422, nil)
	}
	start, end := t.span()
	return socketReply(200, map[string]float64{"start": start, "end": end})
}

func (s *webInput) resource(path string) ([]byte, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.key == "" || s.failed || s.ctx.Err() != nil || !strings.HasPrefix(path, s.key+"/") {
		return nil, ""
	}
	path = strings.TrimPrefix(path, s.key+"/")
	const hls = "application/vnd.apple.mpegurl"
	if path == "master.m3u8" {
		return []byte(`#EXTM3U
#EXT-X-VERSION:7
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="audio",NAME="Audio",DEFAULT=YES,AUTOSELECT=YES,URI="audio.m3u8"
#EXT-X-STREAM-INF:BANDWIDTH=8000000,AUDIO="audio"
video.m3u8
`), hls
	}
	for _, name := range []string{"video", "audio"} {
		t := &s.video
		if name == "audio" {
			t = &s.audio
		}
		if path == name+".m3u8" {
			return t.playlist(name), hls
		}
		if path == name+".mp4" {
			return t.init, name + "/mp4"
		}
		if strings.HasPrefix(path, name+"-") && strings.HasSuffix(path, ".m4s") {
			n, err := strconv.Atoi(path[len(name)+1 : len(path)-4])
			i := n - t.sequence
			if err == nil && i >= 0 && i < len(t.segments) {
				return t.segments[i].data, name + "/mp4"
			}
		}
	}
	return nil, ""
}
func (s *webInput) serve(w http.ResponseWriter, r *http.Request, path string) {
	b, mime := s.resource(path)
	if len(b) == 0 {
		w.WriteHeader(404)
		return
	}
	w.Header().Set("Content-Type", mime)
	http.ServeContent(w, r, path, time.Time{}, bytes.NewReader(b))
}

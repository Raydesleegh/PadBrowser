package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// AVPlayer may bypass NSURLProtocol. Give it only an ephemeral loopback URL.
// Its opaque paths identify resources registered by this playback, never a
// client-provided destination. Only the existing node transport fetches media.
type playback struct {
	web                        *webInput
	client                     *http.Client
	youtube                    bool
	agent, root                string
	mu                         sync.Mutex
	paths                      map[videoSource]string
	resources                  map[string]videoSource
	urlBytes                   int
	windowRefs                 int
	nextID                     uint64
	windows                    map[string][][]string
	refs                       map[string]int
	first                      []byte
	firstUntil                 time.Time
	primary                    string
	failedSources              []videoSource // Exact URLs rejected before the initial stream succeeded.
	hd                         atomic.Pointer[playback]
	watchChecked, guestChecked bool
	webSignedIn                bool
	options                    playbackOptions
	fixedHLS                   map[string]int
	tracks                     map[string]lazyTrack
	generated                  map[string][]byte
}

func (p *playback) allowed(u *url.URL) bool {
	return u != nil && u.Hostname() != "" && u.User == nil && (u.Scheme == "https" || u.Scheme == "http") &&
		(!p.youtube || youtubeMediaURL(u)) && !isAdRequest(filterHost(u), u.Path)
}

var errStream = errors.New("不支持的视频地址或播放列表")

func startPlayback(ctx context.Context, tr http.RoundTripper, address string, session youtubeSession) (string, error) {
	return preparePlayback(ctx, tr, address, session, nil)
}

func preparePlayback(ctx context.Context, tr http.RoundTripper, address string, session youtubeSession, options *playbackOptions) (string, error) {
	u, err := url.Parse(address)
	if err != nil || tr == nil {
		return "", errStream
	}
	id := youtubeID(u)
	p := &playback{youtube: id != "", agent: safariUA, paths: make(map[videoSource]string), resources: make(map[string]videoSource)}
	p.client = &http.Client{Transport: tr, CheckRedirect: func(next *http.Request, via []*http.Request) error {
		if len(via) > 8 || !p.allowed(next.URL) || (via[len(via)-1].URL.Scheme == "https" && next.URL.Scheme != "https") {
			return errStream
		}
		next.Header.Del("Referer")
		return nil
	}}
	var secret [24]byte
	if _, err = rand.Read(secret[:]); err != nil || ctx.Err() != nil {
		return "", errStream
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", errors.New("无法启动本机播放服务")
	}
	p.root = "http://" + listener.Addr().String() + "/" + hex.EncodeToString(secret[:]) + "/"
	serving := false
	defer func() {
		if !serving {
			listener.Close()
		}
	}()
	source := videoSource{address: address}
	if p.youtube {
		session.mobile = u.Host == "m.youtube.com"
		resolve, cancel := context.WithTimeout(ctx, 35*time.Second)
		defer cancel()
		source, p.agent, err = p.resolve(resolve, id, session)
		if err != nil {
			return "", err
		}
	} else {
		switch strings.ToLower(path.Ext(u.Path)) {
		case ".m3u8":
			source.hls = true
		case ".mp4", ".m4v", ".mov":
		default:
			return "", errors.New("请使用 YouTube 视频链接或 MP4、M4V、MOV、M3U8 直链")
		}
	}
	local := p.primary
	if local == "" {
		local, err = p.registerPinned(source)
		if err != nil {
			return "", err
		}
	}
	if ctx.Err() != nil {
		return "", errStream
	}
	p.primary = local
	if options != nil {
		*options = p.options
		if p.youtube {
			p.web = &webInput{ctx: ctx, root: p.root + "web/"}
			options.web = p.web
			context.AfterFunc(ctx, p.web.close)
			options.check = func(height int, seconds float64) error { return p.checkQuality(ctx, height, seconds) }
		}
		if p.youtube && !hasHD(p.options.Qualities) {
			// Capture no cookies in a long-lived closure. The page can update
			// its session and playback data while AVPlayer is starting.
			hadSession, mobile, agent := session.hasCookies(), session.mobile, session.agent
			options.Search = true
			options.search = func(current youtubeSession) qualityUpdate {
				current.agent, current.mobile = agent, mobile
				if hadSession && !current.hasCookies() {
					return qualityUpdate{Note: "观看页会话已变化，请刷新页面后重试。"}
				}
				return p.findHD(ctx, id, current)
			}
		}
	}
	serving = true
	srv := &http.Server{Handler: p, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10,
		BaseContext: func(net.Listener) context.Context { return ctx }}
	context.AfterFunc(ctx, func() { srv.Close() })
	go srv.Serve(listener)
	return local, nil
}

func (p *playback) registerPinned(src videoSource) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	local, err := p.registerLocked(src)
	if err == nil {
		p.refs[local]++
	}
	return local, err
}

func (p *playback) registerLocked(src videoSource) (string, error) {
	u, err := url.Parse(src.address)
	if err != nil || !p.allowed(u) || len(src.address) > 16384 {
		return "", errStream
	}
	if p.refs == nil {
		p.refs = make(map[string]int)
		p.windows = make(map[string][][]string)
	}
	if p.paths == nil {
		p.paths = make(map[videoSource]string)
		p.resources = make(map[string]videoSource)
	}
	if local, ok := p.paths[src]; ok {
		return local, nil
	}
	// Bound memory even for an endlessly changing live playlist.
	if len(p.paths) >= 30000 || p.urlBytes+len(src.address) > 16<<20 {
		return "", errStream
	}
	ext := strings.ToLower(path.Ext(u.Path))
	if src.hls {
		ext = ".m3u8"
	} else {
		switch ext {
		case ".ts", ".m4s", ".aac", ".vtt", ".mov", ".m4v":
		default:
			ext = ".mp4"
		}
	}
	local := p.root + strconv.FormatUint(p.nextID, 10) + ext
	p.nextID++
	p.paths[src], p.resources[local] = local, src
	p.urlBytes += len(src.address)
	return local, nil
}

var mediaRange = regexp.MustCompile(`^bytes=([0-9]{1,19}-[0-9]{0,19}|-[0-9]{1,19})$`)

func (p *playback) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	key := "http://" + r.Host + r.URL.Path
	if hd := p.hd.Load(); hd != nil && strings.HasPrefix(key, hd.root) {
		hd.ServeHTTP(w, r)
		return
	}
	if (r.Method != "GET" && r.Method != "HEAD") || r.URL.RawQuery != "" {
		w.WriteHeader(404)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if p.web != nil && strings.HasPrefix(key, p.web.root) {
		p.web.serve(w, r, strings.TrimPrefix(key, p.web.root))
		return
	}
	if track, ok := p.tracks[key]; ok {
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		data, err := p.loadTrack(ctx, track, p.agent)
		if err != nil {
			w.WriteHeader(502)
			return
		}
		writeManifest(w, r, data)
		return
	}
	height := p.fixedHLS[key]
	if height != 0 {
		key = p.primary
	}
	p.mu.Lock()
	src, ok := p.resources[key]
	p.mu.Unlock()
	generated := p.generated[key]
	if !ok && generated == nil {
		w.WriteHeader(404)
		return
	}
	if generated != nil {
		writeManifest(w, r, generated)
		return
	}
	method := r.Method
	if src.hls {
		p.mu.Lock()
		initial := p.first
		if key != p.primary || time.Now().After(p.firstUntil) {
			initial = nil
		}
		if key == p.primary && r.Method == "GET" {
			p.first = nil
		}
		p.mu.Unlock()
		if initial != nil {
			writeRendition(w, r, initial, height)
			return
		}
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	if src.hls {
		method = "GET"
		var stop context.CancelFunc
		ctx, stop = context.WithTimeout(ctx, 18*time.Second)
		defer stop()
	}
	req, err := http.NewRequestWithContext(ctx, method, src.address, nil)
	if err != nil {
		w.WriteHeader(400)
		return
	}
	req.Header.Set("User-Agent", p.agent)
	req.Header.Set("Accept-Encoding", "identity")
	if v := r.Header.Get("Range"); !src.hls && mediaRange.MatchString(v) {
		req.Header.Set("Range", v)
	}
	res, err := p.requestMedia(req)
	if err != nil {
		w.WriteHeader(502)
		return
	}
	defer res.Body.Close()
	if (res.StatusCode != 200 && res.StatusCode != 206) || (res.Header.Get("Content-Encoding") != "" && res.Header.Get("Content-Encoding") != "identity") {
		w.WriteHeader(502)
		return
	}
	if src.hls {
		manifest, err := p.playlistFor(key, res.Request.URL, res.Body)
		if err != nil {
			w.WriteHeader(502)
			return
		}
		writeRendition(w, r, manifest, height)
		return
	}
	// Never forward remote redirects, playlist MIME types or a disguised
	// manifest to the native player. Stream the bytes without a file cache.
	kind, _, _ := strings.Cut(res.Header.Get("Content-Type"), ";")
	if !allowedMediaType(kind) {
		w.WriteHeader(502)
		return
	}
	if kind == "" {
		kind = "application/octet-stream"
	}
	reader := bufio.NewReader(&idleReader{Reader: res.Body, cancel: cancel, timeout: mediaIdle})
	if r.Method == "GET" && (res.StatusCode == 200 || strings.HasPrefix(res.Header.Get("Content-Range"), "bytes 0-")) {
		start, peekErr := reader.Peek(16)
		if peekErr != nil && peekErr != io.EOF {
			w.WriteHeader(502)
			return
		}
		if bytes.HasPrefix(bytes.TrimSpace(bytes.TrimPrefix(start, []byte{0xef, 0xbb, 0xbf})), []byte("#")) {
			w.WriteHeader(502)
			return
		}
	}
	w.Header().Set("Content-Type", kind)
	for _, key := range []string{"Content-Length", "Content-Range", "Accept-Ranges"} {
		if value := res.Header.Get(key); value != "" {
			w.Header().Set(key, value)
		}
	}
	w.WriteHeader(res.StatusCode)
	if r.Method == "GET" {
		if _, err := io.Copy(w, reader); err != nil {
			panic(http.ErrAbortHandler)
		}
	}
}

func allowedMediaType(kind string) bool {
	switch strings.ToLower(kind) {
	case "video/mp4", "video/mp2t", "audio/mp4", "audio/aac", "video/quicktime", "text/vtt", "application/octet-stream", "video/x-m4v", "":
		return true
	}
	return false
}

const mediaIdle = 20 * time.Second

type idleReader struct {
	io.Reader
	cancel  context.CancelFunc
	timeout time.Duration
	timer   *time.Timer
}

func (r *idleReader) Read(b []byte) (int, error) {
	// Backpressure from a paused player is not a stalled upstream read.
	if r.timer == nil {
		r.timer = time.AfterFunc(r.timeout, r.cancel)
	} else {
		r.timer.Reset(r.timeout)
	}
	n, err := r.Reader.Read(b)
	r.timer.Stop()
	return n, err
}

// Apply the same quality selection to a cached master and a fresh one.
func writeRendition(w http.ResponseWriter, r *http.Request, manifest []byte, height int) {
	if height != 0 {
		manifest = qualityMaster(manifest, height, nil)
		if manifest == nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
	}
	writeManifest(w, r, manifest)
}

func writeManifest(w http.ResponseWriter, r *http.Request, b []byte) {
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	if r.Method == "GET" {
		w.Write(b)
	}
}

func (p *playback) requestMedia(req *http.Request) (*http.Response, error) {
	res, err := p.client.Do(req)
	// Retry only a transient gateway failure before forwarding any bytes.
	if err != nil || (res.StatusCode != 502 && res.StatusCode != 503 && res.StatusCode != 504) || res.Header.Get("Retry-After") != "" {
		return res, err
	}
	res.Body.Close()
	select {
	case <-req.Context().Done():
		return nil, req.Context().Err()
	case <-time.After(300 * time.Millisecond):
	}
	return p.client.Do(req.Clone(req.Context()))
}

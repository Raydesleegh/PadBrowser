package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var videoID = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

func youtubeID(u *url.URL) string {
	if u == nil || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	host := filterHost(u)
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	var id string
	if host == "youtu.be" || host == "www.youtu.be" {
		id = parts[0]
	} else if youtubeHost(host) {
		switch parts[0] {
		case "watch":
			id = u.Query().Get("v")
		case "shorts", "embed", "live":
			if len(parts) == 2 {
				id = parts[1]
			}
		}
	}
	if videoID.MatchString(id) {
		return id
	}
	return ""
}

const safariUA = "Mozilla/5.0 (iPad; CPU OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1"

// Desktop Safari advertises native HLS playback, unlike the embedded iOS
// WebView. Use only for the requested desktop view and its related streams.
const desktopSafariUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.3 Safari/605.1.15"
const iosVersion = "20.37.4"
const iosUA = "com.google.ios.youtube/" + iosVersion + " (iPhone16,2; U; CPU iOS 18_3_2 like Mac OS X;)"

type videoSource struct {
	address string
	hls     bool
}

func youtubeMediaURL(u *url.URL) bool {
	return u != nil && u.Scheme == "https" && u.User == nil && (onDomain(filterHost(u), "googlevideo.com") || onDomain(filterHost(u), "youtube.com"))
}

type playerData struct {
	WebSignedIn       bool
	VideoDetails      struct{ VideoID string }
	PlayabilityStatus struct{ Status, Reason string }
	StreamingData     struct {
		HLSManifestURL            string
		ServerAbrStreamingURL     string
		HasServerAbr, HasSignedHD bool
		Formats, AdaptiveFormats  []playerFormat
	}
}

type playerFormat struct {
	URL, MimeType           string
	SignatureCipher, Cipher string
	Height                  int
	InitRange, IndexRange   struct{ Start, End string }
}

func muxedMP4(f playerFormat) bool {
	return f.Height > 0 && f.Height <= 1080 && strings.HasPrefix(f.MimeType, "video/mp4") && strings.Contains(f.MimeType, "avc1") && strings.Contains(f.MimeType, "mp4a")
}

// Decode only the requested video's content, not ads or recommendations.
func videoSources(data []byte, id string) ([]videoSource, error) {
	return new(playerData).sources(data, id)
}

func (player *playerData) sources(data []byte, id string) ([]videoSource, error) {
	if json.NewDecoder(bytes.NewReader(data)).Decode(player) != nil {
		return nil, errVideoFormat
	}
	if player.VideoDetails.VideoID != "" && player.VideoDetails.VideoID != id {
		return nil, errVideoFormat
	}
	// Verification pages commonly omit videoDetails and streamingData.
	status := player.PlayabilityStatus
	reason := strings.ToLower(status.Reason)
	if status.Status != "OK" {
		switch {
		case status.Status == "LOGIN_REQUIRED", strings.Contains(reason, "not a bot"),
			strings.Contains(reason, "不是机器人"), strings.Contains(reason, "不是機器人"):
			return nil, errYouTubeLogin
		case status.Status == "UNPLAYABLE", status.Status == "AGE_CHECK_REQUIRED", status.Status == "CONTENT_CHECK_REQUIRED":
			return nil, errVideoRestricted
		default:
			return nil, errVideoFormat
		}
	}
	if player.VideoDetails.VideoID != id {
		return nil, errVideoFormat
	}
	var sources []videoSource
	stream := player.StreamingData
	if u, err := url.Parse(stream.HLSManifestURL); err == nil && youtubeMediaURL(u) {
		sources = append(sources, videoSource{u.String(), true})
	}
	var best, sd videoSource
	height := 0
	for _, f := range stream.Formats {
		wantSD := f.Height == 360 && sd.address == ""
		if !muxedMP4(f) || (f.Height <= height && !wantSD) {
			continue
		}
		if u, err := url.Parse(f.URL); err == nil && youtubeMediaURL(u) {
			src := videoSource{address: u.String()}
			if wantSD {
				sd = src
			}
			if f.Height > height {
				best, height = src, f.Height
			}
		}
	}
	if best.address != "" {
		sources = append(sources, best)
	}
	// Keep the page's first resolved 360p MP4 as one bounded fallback.
	// A higher format in the same response need not be readable.
	if sd.address != "" && sd != best {
		sources = append(sources, sd)
	}
	return sources, nil
}

// Validate the complete first HLS document, but fetch just the MP4 signature.
func (p *playback) probeSource(ctx context.Context, src videoSource, agent string) bool {
	probe, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(probe, "GET", src.address, nil)
	if err != nil {
		return false
	}
	req.Header.Set("User-Agent", agent)
	if !src.hls {
		req.Header.Set("Range", "bytes=0-15")
	}
	req.Header.Set("Accept-Encoding", "identity")
	res, err := p.client.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	if res.StatusCode != 200 && res.StatusCode != 206 {
		return false
	}
	if enc := res.Header.Get("Content-Encoding"); enc != "" && enc != "identity" {
		return false
	}
	if src.hls {
		key, err := p.registerPinned(src)
		if err != nil {
			return false
		}
		manifest, err := p.playlistFor(key, res.Request.URL, res.Body)
		if err != nil {
			p.mu.Lock()
			p.releasePinLocked(key)
			p.mu.Unlock()
			return false
		}
		p.first = manifest
		p.firstUntil = time.Now().Add(8 * time.Second)
		return true
	}
	head, err := io.ReadAll(io.LimitReader(res.Body, 16))
	if err != nil {
		return false
	}
	return len(head) >= 8 && string(head[4:8]) == "ftyp"
}

var (
	errYouTubeLogin    = errors.New("YouTube 要求登录或确认你不是机器人。请在本应用内完成官方验证，保持当前节点，然后重试。")
	errVideoRestricted = errors.New("YouTube 未允许当前账号播放此视频，请在官网确认年龄、地区或观看权限。")
	errVideoFormat     = errors.New("未找到可用的 HLS、带声音的 MP4 或 H.264 + AAC 分轨。")
	errVideoAddress    = errors.New("YouTube 返回了播放格式，但没有提供可直接读取的媒体地址。")
	errVideoIndex      = errors.New("YouTube 音视频分轨索引无法读取或不受支持。")
	errVideoProbe      = errors.New("视频源不可用或首份播放列表不受支持")
	errVideoRate       = errors.New("YouTube 暂时限制了当前网络的请求频率，请稍后再试。")
	errVideoNetwork    = errors.New("无法通过当前节点连接 YouTube 观看页，请重试。")
	errVideoTimeout    = errors.New("请求 YouTube 观看页超时，请重试。")
	errVideoRedirect   = errors.New("YouTube 观看页跳转异常，已停止加载。")
	errVideoBrowser    = errors.New("YouTube 提示当前浏览器版本不受支持。")
	errVideoPage       = errors.New("已打开 YouTube 观看页，但未识别到播放器数据。")
)

type youtubeSession struct {
	cookie, mobileCookie, agent, snapshot string
	mobile                                bool
}

func (s youtubeSession) hasCookies() bool { return s.cookie != "" || s.mobileCookie != "" }

// A 429 alone indicates throttling, not necessarily an account problem.
func readPlayerResponse(res *http.Response) ([]byte, error) {
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized {
		return nil, errYouTubeLogin
	}
	if res.StatusCode >= 300 && res.StatusCode < 400 {
		if dest, e := url.Parse(res.Header.Get("Location")); e == nil {
			switch {
			case dest.Hostname() == "accounts.google.com", dest.Hostname() == "consent.youtube.com", dest.Path == "/signin", strings.HasPrefix(dest.Path, "/sorry/"):
				return nil, errYouTubeLogin
			case dest.Path == "/supported_browsers" && (dest.Host == "" || dest.Host == "www.youtube.com" || dest.Host == "m.youtube.com"):
				return nil, errVideoBrowser
			}
		}
		return nil, errVideoRedirect
	}
	data, err := readBounded(res.Body, res.ContentLength, maxResource)
	if err != nil {
		return nil, fmt.Errorf("读取 YouTube 播放信息失败：%w", err)
	}
	if !bytes.Contains(data, []byte("ytInitialPlayerResponse")) && (bytes.Contains(data, []byte("captcha-form")) || bytes.Contains(data, []byte("/sorry/index"))) {
		return nil, errYouTubeLogin
	}
	if res.StatusCode == http.StatusTooManyRequests {
		return nil, errVideoRate
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("YouTube 请求失败（HTTP %d）。", res.StatusCode)
	}
	return data, nil
}

// A mobile WebView can be redirected between the desktop and mobile sites.
// Match the exact origins and watch path used for the native cookie snapshots.
func watchRedirect(from *url.URL, res *http.Response, id string) *url.URL {
	switch res.StatusCode {
	case 301, 302, 303, 307, 308:
	default:
		return nil
	}
	next, err := from.Parse(res.Header.Get("Location"))
	if err != nil || next.Scheme != "https" || next.User != nil || next.Opaque != "" ||
		(next.Host != "www.youtube.com" && next.Host != "m.youtube.com") || next.EscapedPath() != "/watch" {
		return nil
	}
	q, err := url.ParseQuery(next.RawQuery)
	if err != nil || len(q["v"]) != 1 || q.Get("v") != id || (next.Host == from.Host && next.RequestURI() == from.RequestURI()) {
		return nil
	}
	return next
}

func watchPlayer(ctx context.Context, tr http.RoundTripper, id string, session youtubeSession) ([]byte, error) {
	return watchPage(ctx, tr, id, session, false)
}

func watchPage(ctx context.Context, tr http.RoundTripper, id string, session youtubeSession, desktop bool) ([]byte, error) {
	if !videoID.MatchString(id) || tr == nil {
		return nil, errVideoFormat
	}
	host := "www.youtube.com"
	if session.mobileCookie != "" && (session.cookie == "" || session.mobile && !desktop) {
		host = "m.youtube.com"
	}
	u := &url.URL{Scheme: "https", Host: host, Path: "/watch", RawQuery: "v=" + id}
	if desktop {
		// Present the desktop site while keeping the same host-scoped cookies.
		u.RawQuery += "&app=desktop"
	}
	for hops := 0; ; hops++ {
		// Rebuild each request. Never forward a previous host's Cookie header.
		page, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
		if err != nil {
			return nil, errVideoFormat
		}
		page.Header.Set("User-Agent", session.agent)
		page.Header.Set("Accept", "text/html")
		cookie := session.cookie
		if u.Host == "m.youtube.com" {
			cookie = session.mobileCookie
		}
		if cookie != "" {
			page.Header.Set("Cookie", cookie)
		}
		res, err := tr.RoundTrip(page)
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				return nil, errVideoTimeout
			}
			return nil, errVideoNetwork
		}
		if next := watchRedirect(u, res, id); next != nil && hops < 3 {
			res.Body.Close()
			u = next
			continue
		}
		html, err := readPlayerResponse(res)
		if err != nil {
			return nil, err
		}
		start, end := initialPlayerRange(html)
		if start == end {
			return nil, errVideoPage
		}
		return html[start:end], nil
	}
}

func guestPlayer(ctx context.Context, client *http.Client, id string) ([]byte, error) {
	payload := `{"context":{"client":{"clientName":"IOS","clientVersion":"` + iosVersion + `","deviceMake":"Apple","deviceModel":"iPhone16,2","osName":"iPhone","osVersion":"18.3.2.22D82"}},"videoId":"` + id + `"}`
	api, _ := http.NewRequestWithContext(ctx, "POST", "https://www.youtube.com/youtubei/v1/player?prettyPrint=false", strings.NewReader(payload))
	api.Header.Set("Content-Type", "application/json")
	api.Header.Set("X-YouTube-Client-Name", "5")
	api.Header.Set("X-YouTube-Client-Version", iosVersion)
	api.Header.Set("User-Agent", iosUA)
	res, err := client.Do(api)
	if err != nil {
		return nil, errVideoNetwork
	}
	return readPlayerResponse(res)
}

func resolveYouTube(ctx context.Context, client *http.Client, id string, session youtubeSession) (videoSource, string, error) {
	return (&playback{client: client, youtube: true}).resolve(ctx, id, session)
}

func (p *playback) resolve(ctx context.Context, id string, session youtubeSession) (videoSource, string, error) {
	client := p.client
	if !videoID.MatchString(id) || client.Transport == nil {
		return videoSource{}, "", errVideoFormat
	}
	if session.agent == "" {
		session.agent = safariUA
	}
	// Only use the guest API for initial playback without a web session. Do not discard an existing web
	// session or retry a denied request under another identity.
	lookup := func(data []byte, err error, agent string) (videoSource, error) {
		if err != nil {
			return videoSource{}, err
		}
		var player playerData
		sources, err := player.sources(data, id)
		if player.WebSignedIn {
			p.webSignedIn = true
		}
		if err != nil {
			return videoSource{}, err
		}
		for i, source := range sources {
			if p.probeSource(ctx, source, agent) {
				if source.hls && i+1 < len(sources) {
					// One startup fallback from this exact response, never a new identity.
					p.options.Backup, _ = p.registerPinned(sources[len(sources)-1])
				}
				p.failedSources = sources[:i]
				p.collectQualities(&player)
				return source, nil
			}
		}
		if video, audio := adaptivePair(player.StreamingData.AdaptiveFormats); video.URL != "" {
			if err := p.adaptiveHLS(ctx, video, audio, agent); err != nil {
				return videoSource{}, errVideoIndex
			}
			p.failedSources = sources
			p.collectQualities(&player)
			return videoSource{p.primary, true}, nil
		}
		if len(sources) > 0 {
			return videoSource{}, errVideoProbe
		}
		stream := player.StreamingData
		if len(stream.Formats)+len(stream.AdaptiveFormats) > 0 {
			for _, formats := range [][]playerFormat{stream.Formats, stream.AdaptiveFormats} {
				for _, f := range formats {
					if f.URL != "" {
						return videoSource{}, errVideoFormat
					}
				}
			}
			return videoSource{}, errVideoAddress
		}
		return videoSource{}, errVideoFormat
	}
	// Prefer the page's current player response, including URLs resolved by
	// the site itself. Never retry authentication or playback denials.
	if session.snapshot != "" && len(session.snapshot) <= maxPlayerJSON {
		src, err := lookup([]byte(session.snapshot), nil, session.agent)
		if err == nil || err == errYouTubeLogin || err == errVideoRate || err == errVideoRestricted {
			return src, session.agent, err
		}
	}
	if session.snapshot == "" && !session.hasCookies() {
		p.guestChecked = true
		data, err := guestPlayer(ctx, client, id)
		src, err := lookup(data, err, iosUA)
		if err == nil || err == errYouTubeLogin || err == errVideoRate || err == errVideoRestricted {
			return src, iosUA, err
		}
	}
	p.watchChecked = true
	data, err := watchPlayer(ctx, client.Transport, id, session)
	src, err := lookup(data, err, session.agent)
	return src, session.agent, err
}

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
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
const iosVersion = "20.37.4"
const iosUA = "com.google.ios.youtube/" + iosVersion + " (iPhone16,2; U; CPU iOS 18_3_2 like Mac OS X;)"

type videoSource struct {
	address string
	hls     bool
}

func youtubeMediaURL(u *url.URL) bool {
	return u != nil && u.Scheme == "https" && u.User == nil && (onDomain(filterHost(u), "googlevideo.com") || onDomain(filterHost(u), "youtube.com"))
}

// Decode only the requested video's content, not adPlacements, playerAds,
// recommendations, video-only adaptive tracks or encrypted URLs.
func videoSources(data []byte, id string) ([]videoSource, error) {
	var player struct {
		VideoDetails      struct{ VideoID string }
		PlayabilityStatus struct{ Status, Reason string }
		StreamingData     struct {
			HLSManifestURL string
			Formats        []struct {
				URL, MimeType string
				Height        int
			}
		}
	}
	if json.NewDecoder(bytes.NewReader(data)).Decode(&player) != nil {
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
	var best videoSource
	height := 0
	for _, f := range stream.Formats {
		if f.Height <= height || f.Height > 1080 || !strings.HasPrefix(f.MimeType, "video/mp4") || !strings.Contains(f.MimeType, "avc1") || !strings.Contains(f.MimeType, "mp4a") {
			continue
		}
		if u, err := url.Parse(f.URL); err == nil && youtubeMediaURL(u) {
			best, height = videoSource{u.String(), false}, f.Height
		}
	}
	if best.address != "" {
		sources = append(sources, best)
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
	errVideoFormat     = errors.New("YouTube 未提供本机支持的 HLS 或带声音的 MP4，或当前节点无法读取视频。")
	errVideoProbe      = errors.New("视频源不可用或首份播放列表不受支持")
	errVideoRate       = errors.New("YouTube 暂时限制了当前网络的请求频率，请稍后再试。")
	errVideoNetwork    = errors.New("无法通过当前节点读取 YouTube，请检查网络后重试。")
)

type youtubeSession struct {
	cookie, agent string
}

// A 429 alone indicates throttling, not necessarily an account problem.
func readPlayerResponse(res *http.Response) ([]byte, error) {
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized {
		return nil, errYouTubeLogin
	}
	if res.StatusCode >= 300 && res.StatusCode < 400 {
		if dest, e := url.Parse(res.Header.Get("Location")); e == nil &&
			(dest.Hostname() == "accounts.google.com" || dest.Hostname() == "consent.youtube.com" || dest.Path == "/signin" || strings.HasPrefix(dest.Path, "/sorry/")) {
			return nil, errYouTubeLogin
		}
		return nil, errVideoNetwork
	}
	data, err := readBounded(res.Body, res.ContentLength, maxResource)
	if err != nil {
		return nil, errVideoNetwork
	}
	if !bytes.Contains(data, []byte("ytInitialPlayerResponse")) && (bytes.Contains(data, []byte("captcha-form")) || bytes.Contains(data, []byte("/sorry/index"))) {
		return nil, errYouTubeLogin
	}
	if res.StatusCode == http.StatusTooManyRequests {
		return nil, errVideoRate
	}
	if res.StatusCode != http.StatusOK {
		return nil, errVideoNetwork
	}
	return data, nil
}

// Read the first-party document through the same node as the browser. Only
// this fixed HTTPS endpoint gets the browser cookie. RoundTrip never follows
// redirects; neither the player client nor any subsequent probe stores it.
func watchPlayer(ctx context.Context, tr http.RoundTripper, id string, session youtubeSession) ([]byte, error) {
	page, err := http.NewRequestWithContext(ctx, "GET", "https://www.youtube.com/watch?v="+id, nil)
	if err != nil || !videoID.MatchString(id) || tr == nil {
		return nil, errVideoFormat
	}
	page.Header.Set("User-Agent", session.agent)
	if session.cookie != "" {
		page.Header.Set("Cookie", session.cookie)
	}
	res, err := tr.RoundTrip(page)
	if err != nil {
		return nil, errVideoNetwork
	}
	html, err := readPlayerResponse(res)
	if err != nil {
		return nil, err
	}
	start, end := initialPlayerRange(html)
	return html[start:end], nil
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
	// The guest API is only for first use. Do not discard an existing web
	// session or retry a denied request under another identity.
	lookup := func(data []byte, err error, agent string) (videoSource, error) {
		if err != nil {
			return videoSource{}, err
		}
		sources, err := videoSources(data, id)
		if err != nil {
			return videoSource{}, err
		}
		for i, source := range sources {
			if p.probeSource(ctx, source, agent) {
				if source.hls && i+1 < len(sources) {
					// One startup fallback from this exact response, never a new identity.
					p.backup, _ = p.registerPinned(sources[i+1])
				}
				return source, nil
			}
		}
		if len(sources) > 0 {
			return videoSource{}, errVideoProbe
		}
		return videoSource{}, errVideoFormat
	}
	if session.cookie == "" {
		data, err := guestPlayer(ctx, client, id)
		src, err := lookup(data, err, iosUA)
		if err != errVideoFormat && err != errVideoNetwork && err != errVideoProbe {
			return src, iosUA, err
		}
	}
	data, err := watchPlayer(ctx, client.Transport, id, session)
	src, err := lookup(data, err, session.agent)
	return src, session.agent, err
}

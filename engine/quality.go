package main

import (
	"bytes"
	"context"
	"regexp"
	"slices"
	"strconv"
	"time"
)

// Only session-local URLs cross the native bridge. Build once before serving.
type playbackOptions struct {
	web       *webInput
	Search    bool `json:"search,omitempty"`
	search    func(youtubeSession) qualityUpdate
	check     func(int, float64) error
	Backup    string         `json:"backup"`
	Qualities map[int]string `json:"qualities"`
}

const maxQualities = 16

var resolution = regexp.MustCompile(`(?:^|,)RESOLUTION=([1-9][0-9]{0,4})x([1-9][0-9]{0,4})(?:,|$)`)

func variantHeight(attrs []byte) int {
	match := resolution.FindSubmatch(attrs)
	if match == nil {
		return 0
	}
	w, _ := strconv.Atoi(string(match[1]))
	h, _ := strconv.Atoi(string(match[2]))
	return min(w, h) // Portrait videos use the short side too.
}

// Inspect only the already validated, localized master. For a fixed quality
// retain the master (including separate audio and subtitle groups), not just
// the video rendition URL. Never fall back silently to an unrelated height.
func qualityMaster(master []byte, height int, visit func(int)) []byte {
	var out bytes.Buffer
	found, skip := false, false
	for len(master) > 0 {
		line, rest, _ := bytes.Cut(master, []byte("\n"))
		master = rest
		if attrs, ok := bytes.CutPrefix(line, []byte("#EXT-X-STREAM-INF:")); ok {
			h := variantHeight(attrs)
			if visit != nil && h > 0 {
				visit(h)
			}
			skip = h != height
			if skip {
				continue
			}
			found = true
		} else if skip && len(line) > 0 && line[0] != '#' {
			skip = false
			continue
		}
		if height > 0 {
			out.Write(line)
			out.WriteByte('\n')
		}
	}
	if !found {
		return nil
	}
	return out.Bytes()
}

func (p *playback) collectQualities(player *playerData) {
	choices := make(map[int]string)
	p.options.Qualities = choices
	if len(p.first) > 0 {
		p.fixedHLS = make(map[string]int)
		qualityMaster(p.first, 0, func(h int) {
			if len(choices) >= maxQualities {
				return
			}
			local := p.root + "hls-" + strconv.Itoa(h) + ".m3u8"
			choices[h] = local
			p.fixedHLS[local] = h
		})
	}
	stream := player.StreamingData
	for _, f := range stream.Formats {
		if len(choices) >= maxQualities || choices[f.Height] != "" || !muxedMP4(f) ||
			slices.Contains(p.failedSources, videoSource{address: f.URL}) {
			continue
		}
		local, err := p.registerPinned(videoSource{address: f.URL})
		if err == nil {
			choices[f.Height] = local
		}
	}
	// Do not fetch additional track indexes until the user chooses a quality.
	video, audio := adaptivePair(stream.AdaptiveFormats)
	if audio.URL == "" {
		return
	}
	if p.primary != "" && p.generated[p.primary] != nil {
		choices[video.Height] = p.primary
	}
	for _, f := range stream.AdaptiveFormats {
		if len(choices) >= maxQualities || choices[f.Height] != "" || !adaptiveVideo(f) {
			continue
		}
		name := "video-" + strconv.Itoa(f.Height) + ".m3u8"
		if !p.prepareTrack("audio.m3u8", audio) || !p.prepareTrack(name, f) {
			continue
		}
		local := p.root + "master-" + strconv.Itoa(f.Height) + ".m3u8"
		p.generated[local] = p.trackMaster(name)
		choices[f.Height] = local
	}
}

// The web player sometimes exposes only the selected 360p MP4. Keep the
// working relay intact; a second master needs its own primary, UA and tracks.
type qualityUpdate struct {
	Qualities map[int]string `json:"qualities,omitempty"`
	Note      string         `json:"note,omitempty"`
}

func hasHD(choices map[int]string) bool {
	for h := range choices {
		if h >= 720 {
			return true
		}
	}
	return false
}

// Validate each response independently. No cookies, remote URLs or signed
// queries cross the native bridge, and tracks from different sources never mix.
func (p *playback) additionalHD(ctx context.Context, id string, data []byte, agent string, report *hdReport) (*playback, error) {
	var player playerData
	sources, err := player.sources(data, id)
	if err != nil {
		return nil, err
	}
	report.webSignedIn = report.webSignedIn || player.WebSignedIn
	extra := &playback{client: p.client, youtube: true, agent: agent, root: p.root + "hd/"}
	// The live snapshot may still contain the addresses that failed at
	// startup. Exclude only those URLs, not a refreshed rendition.
	extra.failedSources = p.failedSources
	if len(sources) > 0 && sources[0].hls && !slices.Contains(p.failedSources, sources[0]) &&
		extra.probeSource(ctx, sources[0], agent) {
		extra.primary = extra.paths[sources[0]]
	}
	extra.collectQualities(&player)
	// Retain the validated master for the first manual selection only.
	if len(extra.fixedHLS) == 0 {
		extra.first = nil
	}
	if !hasHD(extra.options.Qualities) {
		report.observe(&player, extra.primary != "")
		return nil, nil
	}
	return extra, nil
}

// Aggregate format capabilities only, not addresses or account information.
type hdReport struct {
	webSignedIn                                   bool
	hasHD, directHD, compatibleHD, failedManifest bool
	serverAbr, signedHD                           bool
}

func (r *hdReport) observe(player *playerData, gotManifest bool) {
	stream := player.StreamingData
	// These are protocol hints only, never destinations for the media relay.
	r.serverAbr = r.serverAbr || stream.HasServerAbr || stream.ServerAbrStreamingURL != ""
	r.signedHD = r.signedHD || stream.HasSignedHD
	if stream.HLSManifestURL != "" && !gotManifest {
		r.failedManifest = true
	}
	for _, formats := range [][]playerFormat{stream.Formats, stream.AdaptiveFormats} {
		for _, f := range formats {
			if f.Height < 720 {
				continue
			}
			r.hasHD = true
			if f.URL == "" {
				r.signedHD = r.signedHD || f.SignatureCipher != "" || f.Cipher != ""
				continue
			}
			r.directHD = true
			if adaptiveVideo(f) {
				r.compatibleHD = true
			}
		}
	}
}

func (r hdReport) note() string {
	switch {
	case r.failedManifest:
		return "观看页的 HLS 播放清单无法读取或不受支持。"
	case r.compatibleHD:
		return "观看页有高清视频，但缺少可用的音轨或分段索引。"
	case r.directHD:
		return "观看页提供的高清编码或分辨率不受本播放器支持。"
	case r.serverAbr && r.signedHD:
		return "网页使用 SABR 和签名格式，未找到系统播放器可用的高清清单。"
	case r.serverAbr:
		return "网页提供了 SABR 流，系统播放器不支持该协议，未找到兼容的高清清单。"
	case r.signedHD:
		return "网页的高清格式需要由网站播放器处理签名，未找到可用的高清清单。"
	case r.hasHD:
		return "观看页列出了高清画质，但没有提供可直接播放的高清地址。"
	default:
		return "本次观看页只提供了标清画质。"
	}
}

// Report stable, user-facing reasons only. Never include response text or URLs.
func hdFailure(err error) qualityUpdate {
	switch err {
	case errYouTubeLogin:
		return qualityUpdate{Note: "高清查询需要 YouTube 登录或验证。"}
	case errVideoRestricted:
		return qualityUpdate{Note: "YouTube 限制了这次高清查询。"}
	case errVideoRate:
		return qualityUpdate{Note: "YouTube 暂时限制请求，请稍后重试。"}
	case errVideoPage:
		return qualityUpdate{Note: "观看页中没有找到播放器数据。"}
	case errVideoFormat:
		return qualityUpdate{Note: "播放信息格式不支持或与当前视频不匹配。"}
	case errVideoTimeout, context.DeadlineExceeded:
		return qualityUpdate{Note: "查询高清画质超时，仍可使用原画质。"}
	default:
		return qualityUpdate{Note: "高清查询失败，仍可使用原画质。"}
	}
}

func hdSourceFailure(source string, err error) qualityUpdate {
	result := hdFailure(err)
	result.Note = source + "：" + result.Note
	return result
}

func (p *playback) findHD(ctx context.Context, id string, session youtubeSession) qualityUpdate {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	if ctx.Err() != nil {
		return hdFailure(ctx.Err())
	}
	if session.agent == "" {
		session.agent = safariUA
	}
	var extra *playback
	report := hdReport{webSignedIn: p.webSignedIn}
	if len(session.snapshot) > 0 && len(session.snapshot) <= maxPlayerJSON {
		var err error
		extra, err = p.additionalHD(ctx, id, []byte(session.snapshot), session.agent, &report)
		if err != nil {
			return hdSourceFailure("当前页面", err)
		}
	}
	if extra == nil && report.webSignedIn && !session.hasCookies() {
		return qualityUpdate{Note: "网页已登录，但播放器未获得观看页会话。请刷新观看页。"}
	}
	// Never downgrade a browser session to the anonymous iOS endpoint.
	// The desktop view is still a /watch navigation with host-scoped cookies.
	for _, desktop := range []bool{false, true} {
		if extra != nil || ctx.Err() != nil {
			break
		}
		if (!desktop && p.watchChecked) || (desktop && !session.hasCookies()) {
			continue
		}
		view := session
		if desktop {
			// app=desktop alone leaves the mobile WebView's media profile in
			// effect. Keep the matching profile for the master and segments.
			view.agent = desktopSafariUA
		}
		pageCtx, stop := context.WithTimeout(ctx, 6*time.Second)
		data, err := watchPage(pageCtx, p.client.Transport, id, view, desktop)
		if err == nil {
			extra, err = p.additionalHD(pageCtx, id, data, view.agent, &report)
		}
		if pageCtx.Err() != nil {
			err = pageCtx.Err()
		}
		stop()
		if err != nil {
			if desktop {
				return hdSourceFailure("桌面观看页", err)
			}
			return hdSourceFailure("观看页", err)
		}
	}
	if extra == nil && !session.hasCookies() && !report.webSignedIn && !p.guestChecked && ctx.Err() == nil {
		data, err := guestPlayer(ctx, p.client, id)
		if err == nil {
			extra, err = p.additionalHD(ctx, id, data, iosUA, &report)
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		if err != nil {
			return hdSourceFailure("公开播放接口", err)
		}
	}
	if ctx.Err() != nil {
		return hdFailure(ctx.Err())
	}
	if extra == nil {
		return qualityUpdate{Note: report.note()}
	}
	added := make(map[int]string)
	for h, url := range extra.options.Qualities {
		if p.options.Qualities[h] == "" {
			added[h] = url
		}
	}
	p.hd.Store(extra)
	return qualityUpdate{Qualities: added}
}

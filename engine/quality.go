package main

import (
	"bytes"
	"context"
	"regexp"
	"strconv"
	"time"
)

// Only session-local URLs cross the native bridge. Build once before serving.
type playbackOptions struct {
	Search    bool `json:"search,omitempty"`
	search    func() qualityUpdate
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

func (p *playback) collectQualities(player *playerData, failedMP4 string) {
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
		if len(choices) >= maxQualities || choices[f.Height] != "" || f.URL == failedMP4 || !muxedMP4(f) {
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
func (p *playback) additionalHD(ctx context.Context, id string, data []byte, agent string) (*playback, error) {
	var player playerData
	sources, err := player.sources(data, id)
	if err != nil {
		return nil, err
	}
	extra := &playback{client: p.client, youtube: true, agent: agent, root: p.root + "hd/"}
	if len(sources) > 0 && sources[0].hls && extra.probeSource(ctx, sources[0], agent) {
		extra.primary = extra.paths[sources[0]]
	}
	extra.collectQualities(&player, "")
	// Fixed variants fetch a fresh master. Don't retain the auto-start cache.
	extra.first = nil
	if !hasHD(extra.options.Qualities) {
		return nil, nil
	}
	return extra, nil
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
	case nil:
		return qualityUpdate{Note: "本次未取得兼容的高清播放地址，仍可使用原画质。"}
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
	var extra *playback
	if !p.watchChecked {
		// Recheck the same watch page, using its exact host-scoped session.
		pageCtx, stop := context.WithTimeout(ctx, 5*time.Second)
		if session.agent == "" {
			session.agent = safariUA
		}
		data, err := watchPlayer(pageCtx, p.client.Transport, id, session)
		if err == nil {
			extra, err = p.additionalHD(pageCtx, id, data, session.agent)
		}
		if pageCtx.Err() != nil {
			err = pageCtx.Err()
		}
		stop()
		if err != nil {
			return hdSourceFailure("观看页", err)
		}
	}
	if extra == nil && !p.guestChecked && ctx.Err() == nil {
		// Only supplement successful playback and an allowed watch response.
		// Do not discard the original session or retry a denial as a guest.
		data, err := guestPlayer(ctx, p.client, id)
		if err == nil {
			extra, err = p.additionalHD(ctx, id, data, iosUA)
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		if err != nil {
			return hdSourceFailure("公开播放接口", err)
		}
	}
	if extra == nil || ctx.Err() != nil {
		return hdFailure(ctx.Err())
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

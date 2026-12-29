package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// A valid master and VOD duration do not imply that the CDN serves media.
// Only check the selected rendition. Keep the original player running until
// the target segment has returned media, not merely an HTTP HEAD response.
func (p *playback) checkQuality(ctx context.Context, height int, seconds float64) error {
	if ctx.Err() != nil {
		return errors.New("播放已结束")
	}
	if height == 0 {
		return nil
	}
	if p.options.Qualities[height] == "" {
		extra := p.hd.Load()
		if extra == nil || extra.options.Qualities[height] == "" {
			return errStream
		}
		p = extra
	}
	// MP4 and locally generated split tracks have no remote HLS variants.
	if p.fixedHLS[p.options.Qualities[height]] == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	master, err := p.checkPlaylist(ctx, p.primary)
	if err != nil {
		return err
	}
	variant := qualityMaster(master, height, nil)
	child := ""
	for _, line := range strings.Split(string(variant), "\n") {
		if line != "" && line[0] != '#' {
			child = line
			break
		}
	}
	if child == "" {
		return errors.New("清单已不包含所选画质")
	}
	playlist, err := p.checkPlaylist(ctx, child)
	if err != nil {
		return err
	}
	key := segmentAt(playlist, seconds)
	if key == "" {
		return errors.New("未找到可用的视频分片")
	}
	res, err := p.checkResource(ctx, key, false)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	// A regular GET, as used by AVPlayer for a complete TS segment. Stop
	// reading after the prefix; do not retain the segment or follow markup.
	var head [188]byte
	n, err := io.ReadFull(res.Body, head[:])
	if err != nil || n != len(head) {
		return errors.New("视频分片为空或不完整")
	}
	kind, _, _ := strings.Cut(res.Header.Get("Content-Type"), ";")
	if !allowedMediaType(kind) || bytes.HasPrefix(bytes.TrimSpace(head[:]), []byte("#")) ||
		(strings.HasSuffix(key, ".ts") && head[0] != 0x47 && !bytes.HasPrefix(head[:], []byte("ID3"))) {
		return errors.New("服务器未返回可播放的视频分片")
	}
	return nil
}

// Keys come exclusively from validated, localized playlists. A caller cannot
// choose an upstream URL, supply headers, or leave this playback's transport.
func (p *playback) checkResource(ctx context.Context, key string, playlist bool) (*http.Response, error) {
	p.mu.Lock()
	src, ok := p.resources[key]
	p.mu.Unlock()
	if !ok || src.hls != playlist {
		return nil, errStream
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src.address, nil)
	if err != nil {
		return nil, errStream
	}
	req.Header.Set("User-Agent", p.agent)
	req.Header.Set("Accept-Encoding", "identity")
	res, err := p.requestMedia(req)
	if err != nil {
		return nil, errors.New("无法通过当前节点读取所选画质")
	}
	if res.StatusCode != 200 && res.StatusCode != 206 {
		res.Body.Close()
		part := "视频分片"
		if playlist {
			part = "播放清单"
		}
		if res.StatusCode == http.StatusForbidden {
			return nil, fmt.Errorf("服务器拒绝读取%s（HTTP 403）", part)
		}
		return nil, fmt.Errorf("%s请求失败（HTTP %d）", part, res.StatusCode)
	}
	if enc := res.Header.Get("Content-Encoding"); enc != "" && enc != "identity" {
		res.Body.Close()
		return nil, errStream
	}
	return res, nil
}

func (p *playback) checkPlaylist(ctx context.Context, key string) ([]byte, error) {
	if key == p.primary {
		p.mu.Lock()
		cached := p.first
		valid := time.Now().Before(p.firstUntil)
		p.mu.Unlock()
		if valid && cached != nil {
			return cached, nil
		}
	}
	res, err := p.checkResource(ctx, key, true)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	data, err := p.playlistFor(key, res.Request.URL, res.Body)
	if err != nil {
		return nil, errors.New("所选画质的播放清单不可用")
	}
	if key == p.primary {
		p.mu.Lock()
		p.first, p.firstUntil = data, time.Now().Add(8*time.Second)
		p.mu.Unlock()
	}
	return data, nil
}

// Use EXTINF durations (including fractional seconds), not the target
// duration. A live stream joins its current window rather than the VOD clock.
func segmentAt(playlist []byte, seconds float64) string {
	live := !bytes.Contains(playlist, []byte("\n#EXT-X-ENDLIST"))
	var last string
	var duration float64
	for len(playlist) > 0 {
		line, rest, _ := bytes.Cut(playlist, []byte("\n"))
		playlist = rest
		if raw, ok := bytes.CutPrefix(line, []byte("#EXTINF:")); ok {
			value, _, _ := bytes.Cut(raw, []byte(","))
			duration, _ = strconv.ParseFloat(string(value), 64)
		} else if len(line) > 0 && line[0] != '#' && duration > 0 && !math.IsInf(duration, 0) {
			last = string(line)
			if !live && seconds < duration {
				return last
			}
			seconds -= duration
			duration = 0
		}
	}
	return last
}

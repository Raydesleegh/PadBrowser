package main

import (
	"bytes"
	"regexp"
	"strconv"
)

// Only session-local URLs cross the native bridge. Build once before serving.
type playbackOptions struct {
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
	if p.primary != "" {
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

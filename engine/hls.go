package main

import (
	"errors"
	"io"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"
)

const maxManifest = 2 << 20

var uriAttr = regexp.MustCompile(`(?:^|,)URI="([^"\r\n]+)"`)

// Resolve references against the final upstream URL (including redirects).
// Only known HLS tags reach AVPlayer. Never pass through remote keys, URL
// variables, content steering, interstitial assets or unknown extensions.
func (p *playback) playlist(base *url.URL, body io.Reader) ([]byte, error) {
	return p.playlistFor(base.String(), base, body)
}

func (p *playback) playlistFor(key string, base *url.URL, body io.Reader) ([]byte, error) {
	data, err := readBounded(body, -1, maxManifest)
	if err != nil || len(data) > maxManifest || !utf8.Valid(data) {
		return nil, errStream
	}
	text := strings.TrimPrefix(string(data), "\ufeff")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if !strings.HasPrefix(text, "#EXTM3U\n") || strings.ContainsAny(text, "\r\x00") {
		return nil, errStream
	}
	// Commit references only after the entire manifest passes validation.
	p.mu.Lock()
	defer p.mu.Unlock()
	// A late response must not resurrect an evicted nested playlist.
	if p.root != "" && strings.HasPrefix(key, p.root) && !p.resources[key].hls {
		return nil, errStream
	}
	var window []string
	committed := false
	defer func() {
		if !committed {
			p.releaseLocked(window)
		}
	}()
	localize := func(raw string, nested bool) (string, error) {
		if p.windowRefs >= 120000 {
			return "", errStream
		}
		u, err := base.Parse(raw)
		if err != nil || raw == "" || strings.Contains(raw, "{$") || (base.Scheme == "https" && u.Scheme != "https") {
			return "", errStream
		}
		local, err := p.registerLocked(videoSource{u.String(), nested})
		if err == nil {
			window = append(window, local)
			p.refs[local]++
			p.windowRefs++
		}
		return local, err
	}
	var out strings.Builder
	variant, skip, playable := false, false, false
	// Only splice complete, explicitly marked breaks in a finished VOD.
	vod := strings.Contains(text, "\n#EXT-X-ENDLIST")
	for text != "" {
		var raw string
		raw, text, _ = strings.Cut(text, "\n")
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		tag, attrs, _ := strings.Cut(line, ":")
		if tag == "#EXT-X-CUE-OUT" && vod {
			skip = true
			continue
		}
		if skip {
			if tag == "#EXT-X-CUE-IN" {
				skip = false
				out.WriteString("#EXT-X-DISCONTINUITY\n")
			}
			continue
		}
		if !strings.HasPrefix(line, "#") {
			line, err = localize(line, variant)
			if err != nil {
				return nil, err
			}
			variant = false
			playable = true
		} else {
			switch tag {
			case "#EXT-X-KEY", "#EXT-X-SESSION-KEY":
				if attrs != "METHOD=NONE" {
					return nil, errors.New("不支持加密播放列表")
				}
				continue
			case "#EXT-X-MEDIA", "#EXT-X-I-FRAME-STREAM-INF", "#EXT-X-MAP":
				match := uriAttr.FindStringSubmatchIndex(attrs)
				if match == nil {
					if tag != "#EXT-X-MEDIA" || strings.Contains(attrs, "URI") {
						return nil, errStream
					}
				} else {
					if strings.Count(attrs, "URI=") != 1 {
						return nil, errStream
					}
					local, err := localize(attrs[match[2]:match[3]], tag != "#EXT-X-MAP")
					if err != nil {
						return nil, err
					}
					line = tag + ":" + attrs[:match[2]] + local + attrs[match[3]:]
				}
			case "#EXT-X-STREAM-INF":
				variant = true
			case "#EXTM3U", "#EXTINF", "#EXT-X-VERSION", "#EXT-X-TARGETDURATION", "#EXT-X-MEDIA-SEQUENCE",
				"#EXT-X-DISCONTINUITY", "#EXT-X-DISCONTINUITY-SEQUENCE", "#EXT-X-PLAYLIST-TYPE", "#EXT-X-ENDLIST",
				"#EXT-X-BYTERANGE", "#EXT-X-PROGRAM-DATE-TIME", "#EXT-X-INDEPENDENT-SEGMENTS", "#EXT-X-I-FRAMES-ONLY", "#EXT-X-START":
			default:
				continue
			}
		}
		out.WriteString(line)
		out.WriteByte('\n')
		if out.Len() > 2*maxManifest {
			return nil, errStream
		}
	}
	if skip || variant || !playable {
		return nil, errStream
	}
	// Retain two prior windows for AVPlayer requests already queued. Entries
	// shared by audio/video variants are removed only on the last release.
	windows := append(p.windows[key], window)
	if len(windows) > 3 {
		p.releaseLocked(windows[0])
		windows[0] = nil
		windows = windows[1:]
	}
	p.windows[key] = windows
	committed = true
	return []byte(out.String()), nil
}

func (p *playback) releaseLocked(window []string) {
	p.windowRefs -= len(window)
	for _, local := range window {
		p.releasePinLocked(local)
	}
}

func (p *playback) releasePinLocked(local string) {
	p.refs[local]--
	if p.refs[local] > 0 {
		return
	}
	src := p.resources[local]
	delete(p.refs, local)
	delete(p.paths, src)
	delete(p.resources, local)
	p.urlBytes -= len(src.address)
	if children := p.windows[local]; children != nil {
		delete(p.windows, local)
		for _, child := range children {
			p.releaseLocked(child)
		}
	}
}

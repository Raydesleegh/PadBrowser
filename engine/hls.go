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
	data, err := io.ReadAll(io.LimitReader(body, maxManifest+1))
	if err != nil || len(data) > maxManifest || !utf8.Valid(data) {
		return nil, errStream
	}
	text := strings.TrimPrefix(string(data), "\ufeff")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if !strings.HasPrefix(text, "#EXTM3U\n") || strings.ContainsAny(text, "\r\x00") {
		return nil, errStream
	}
	localize := func(raw string, nested bool) (string, error) {
		u, err := base.Parse(raw)
		if err != nil || raw == "" || strings.Contains(raw, "{$") || (base.Scheme == "https" && u.Scheme != "https") {
			return "", errStream
		}
		return p.register(videoSource{u.String(), nested})
	}
	var out strings.Builder
	variant, skip := false, false
	// Only splice complete, explicitly marked breaks in a finished VOD.
	vod := strings.Contains(text, "\n#EXT-X-ENDLIST")
	for _, raw := range strings.Split(text, "\n") {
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
	if skip || variant {
		return nil, errStream
	}
	return []byte(out.String()), nil
}

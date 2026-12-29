package main

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Only clear, directly addressed fragmented MP4 tracks. The player reads
// their original byte ranges via our existing relay; no transcoding or JS.
func adaptivePair(formats []playerFormat) (video, audio playerFormat) {
	for _, f := range formats {
		u, err := url.Parse(f.URL)
		if err != nil || !youtubeMediaURL(u) || f.InitRange.Start != "0" || f.IndexRange.End == "" {
			continue
		}
		if strings.HasPrefix(f.MimeType, "video/mp4") && strings.Contains(f.MimeType, "avc1") && f.Height > video.Height && f.Height <= 1080 {
			video = f
		}
		if strings.HasPrefix(f.MimeType, "audio/mp4") && strings.Contains(f.MimeType, "mp4a.40.2") && audio.URL == "" {
			audio = f
		}
	}
	if audio.URL == "" {
		video = playerFormat{}
	}
	return
}

func (p *playback) adaptiveHLS(ctx context.Context, video, audio playerFormat, agent string) error {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	v, err := p.trackPlaylist(ctx, video, agent)
	if err != nil {
		return err
	}
	a, err := p.trackPlaylist(ctx, audio, agent)
	if err != nil {
		return err
	}
	p.primary = p.root + "master.m3u8"
	p.generated = map[string][]byte{
		p.primary:             []byte("#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"audio\",NAME=\"Audio\",DEFAULT=YES,AUTOSELECT=YES,URI=\"" + p.root + "audio.m3u8\"\n#EXT-X-STREAM-INF:BANDWIDTH=8000000,AUDIO=\"audio\"\n" + p.root + "video.m3u8\n"),
		p.root + "video.m3u8": v,
		p.root + "audio.m3u8": a,
	}
	return nil
}

func (p *playback) trackPlaylist(ctx context.Context, f playerFormat, agent string) ([]byte, error) {
	initEnd, e1 := strconv.Atoi(f.InitRange.End)
	start, e2 := strconv.Atoi(f.IndexRange.Start)
	end, e3 := strconv.Atoi(f.IndexRange.End)
	if e1 != nil || e2 != nil || e3 != nil || initEnd < 7 || start <= initEnd || end < start || end >= 512<<10 {
		return nil, errStream
	}
	local, err := p.registerPinned(videoSource{address: f.URL})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", f.URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", agent)
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", end))
	res, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 206 || !strings.HasPrefix(res.Header.Get("Content-Range"), fmt.Sprintf("bytes 0-%d/", end)) {
		return nil, errStream
	}
	data, err := readBounded(res.Body, res.ContentLength, end+1)
	if err != nil || len(data) != end+1 || string(data[4:8]) != "ftyp" {
		return nil, errStream
	}
	return indexPlaylist(data[start:], initEnd+1, end+1, local)
}

// ISO BMFF SegmentIndexBox, versions 0 and 1. Reject hierarchical
// references, overflowing offsets and oversized or truncated tables.
func indexPlaylist(box []byte, initLen, after int, local string) ([]byte, error) {
	be := binary.BigEndian
	if len(box) < 32 || int(be.Uint32(box)) != len(box) || string(box[4:8]) != "sidx" || box[8] > 1 {
		return nil, errStream
	}
	scale := be.Uint32(box[16:])
	pos := 32
	offset := uint64(be.Uint32(box[24:]))
	if box[8] == 1 {
		if len(box) < 40 {
			return nil, errStream
		}
		pos = 40
		offset = be.Uint64(box[28:])
	}
	count := int(be.Uint16(box[pos-2:]))
	if scale == 0 || count == 0 || count > 8192 || pos+count*12 != len(box) || offset > 1<<60 {
		return nil, errStream
	}
	offset += uint64(after)
	var body strings.Builder
	var longest float64
	for ; pos < len(box); pos += 12 {
		size := be.Uint32(box[pos:])
		seconds := float64(be.Uint32(box[pos+4:])) / float64(scale)
		if size == 0 || size>>31 != 0 || seconds <= 0 || seconds > 3600 {
			return nil, errStream
		}
		longest = math.Max(longest, seconds)
		fmt.Fprintf(&body, "#EXTINF:%.6f,\n#EXT-X-BYTERANGE:%d@%d\n%s\n", seconds, size, offset, local)
		offset += uint64(size)
	}
	head := fmt.Sprintf("#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXT-X-TARGETDURATION:%d\n#EXT-X-MAP:URI=\"%s\",BYTERANGE=\"%d@0\"\n", int(math.Ceil(longest)), local, initLen)
	return []byte(head + body.String() + "#EXT-X-ENDLIST\n"), nil
}

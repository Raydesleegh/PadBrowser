package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
)

// A narrowly scoped fMP4 sink for clear, single-track AVC and AAC content.
// appendBuffer boundaries are NOT box boundaries (even a header may split).
const maxWebBox = 6 << 20

var errWebFragment = errors.New("invalid clear media fragment")
var webBE = binary.BigEndian

type webFragment struct {
	at, duration float64
	data         []byte
}

type webTrack struct {
	pending, init, prefix  []byte
	scale, defaultDuration uint32
	height, sequence       int
	segments               []webFragment
	ended                  bool
}

// Return the payload of a bounded, ordinary ISO box. This path does not
// accept extended sizes, encrypted tracks or references to external files.
func webBox(data []byte, path ...string) []byte {
	for _, kind := range path {
		var payload []byte
		for len(data) >= 8 {
			n := int(webBE.Uint32(data))
			if n < 8 || n > len(data) {
				return nil
			}
			if string(data[4:8]) == kind {
				payload = data[8:n]
				break
			}
			data = data[n:]
		}
		if payload == nil {
			return nil
		}
		data = payload
	}
	return data
}

func (t *webTrack) configure(moov []byte, video bool) error {
	trak := webBox(moov, "trak")
	mdia := webBox(trak, "mdia")
	mdhd := webBox(mdia, "mdhd")
	stsd := webBox(mdia, "minf", "stbl", "stsd")
	trex := webBox(moov, "mvex", "trex")
	if len(mdhd) < 16 || mdhd[0] > 1 || len(stsd) < 16 || len(trex) < 16 || webBox(moov, "pssh") != nil {
		return errWebFragment
	}
	offset := 12 + int(mdhd[0])*8
	if len(mdhd) < offset+4 || webBE.Uint32(stsd[4:]) != 1 {
		return errWebFragment
	}
	t.scale = webBE.Uint32(mdhd[offset:])
	t.defaultDuration = webBE.Uint32(trex[12:])
	if t.scale == 0 {
		return errWebFragment
	}
	if video {
		avc := webBox(stsd[8:], "avc1")
		if len(avc) < 28 {
			return errWebFragment
		}
		w, h := int(webBE.Uint16(avc[24:])), int(webBE.Uint16(avc[26:]))
		if w == 0 || h == 0 || w > 1920 || h > 1920 {
			return errWebFragment
		}
		t.height = min(w, h)
	} else if webBox(stsd[8:], "mp4a") == nil {
		return errWebFragment
	}
	return nil
}

func (t *webTrack) timing(moof []byte) (float64, float64, error) {
	traf := webBox(moof, "traf")
	head, base, run := webBox(traf, "tfhd"), webBox(traf, "tfdt"), webBox(traf, "trun")
	if len(head) < 8 || len(base) < 8 || len(run) < 8 || t.scale == 0 || base[0] > 1 || webBox(traf, "senc") != nil {
		return 0, 0, errWebFragment
	}
	var pts uint64
	if base[0] == 1 {
		if len(base) < 12 {
			return 0, 0, errWebFragment
		}
		pts = webBE.Uint64(base[4:])
	} else {
		pts = uint64(webBE.Uint32(base[4:]))
	}
	flags := webBE.Uint32(head) & 0xffffff
	pos := 8
	if flags&1 != 0 {
		pos += 8
	}
	if flags&2 != 0 {
		pos += 4
	}
	dur := uint64(t.defaultDuration)
	if flags&8 != 0 {
		if pos+4 > len(head) {
			return 0, 0, errWebFragment
		}
		dur = uint64(webBE.Uint32(head[pos:]))
	}
	flags = webBE.Uint32(run) & 0xffffff
	count := int(webBE.Uint32(run[4:]))
	if count < 1 || count > 65536 {
		return 0, 0, errWebFragment
	}
	pos = 8
	if flags&1 != 0 {
		pos += 4
	}
	if flags&4 != 0 {
		pos += 4
	}
	stride := 0
	for bit := uint32(0x100); bit <= 0x800; bit <<= 1 {
		if flags&bit != 0 {
			stride += 4
		}
	}
	if pos+stride*count > len(run) {
		return 0, 0, errWebFragment
	}
	if flags&0x100 != 0 {
		dur = 0
		for i := 0; i < count; i++ {
			dur += uint64(webBE.Uint32(run[pos:]))
			pos += stride
		}
	} else {
		dur *= uint64(count)
	}
	seconds := float64(dur) / float64(t.scale)
	if seconds <= 0 || seconds > 15 {
		return 0, 0, errWebFragment
	}
	return float64(pts) / float64(t.scale), seconds, nil
}

func (t *webTrack) append(data []byte, video bool) error {
	if len(data) == 0 || len(data)+len(t.pending) > maxWebBox+(1<<20) {
		return errWebFragment
	}
	t.pending = append(t.pending, data...)
	for len(t.pending) >= 8 {
		n := int(webBE.Uint32(t.pending))
		if n < 8 || n > maxWebBox {
			return errWebFragment
		}
		if n > len(t.pending) {
			switch string(t.pending[4:8]) {
			case "ftyp", "moov", "moof", "mdat", "styp", "sidx", "emsg", "prft", "free":
			default:
				return errWebFragment
			}
			break
		}
		box := t.pending[:n]
		t.pending = t.pending[n:]
		switch string(box[4:8]) {
		case "ftyp":
			if n > 4096 {
				return errWebFragment
			}
			t.prefix = bytes.Clone(box)
		case "moov":
			if n > 512<<10 || len(t.prefix) < 8 || string(t.prefix[4:8]) != "ftyp" {
				return errWebFragment
			}
			if err := t.configure(box[8:], video); err != nil {
				return err
			}
			init := append(t.prefix, box...)
			if len(t.segments) > 0 && !bytes.Equal(t.init, init) {
				return errWebFragment
			}
			t.init = init
			t.prefix = nil
		case "moof":
			if n > 512<<10 || t.init == nil || t.prefix != nil {
				return errWebFragment
			}
			t.prefix = bytes.Clone(box)
		case "mdat":
			if len(t.prefix) < 8 || string(t.prefix[4:8]) != "moof" || n <= 8 {
				return errWebFragment
			}
			at, d, err := t.timing(t.prefix[8:])
			if err != nil {
				return err
			}
			if len(t.segments) > 0 {
				prev := t.segments[len(t.segments)-1]
				if at <= prev.at {
					t.prefix = nil
					continue
				}
				if math.Abs(at-prev.at-prev.duration) > 0.25 {
					return errWebFragment
				}
			}
			data := make([]byte, len(t.prefix)+n)
			copy(data, t.prefix)
			copy(data[len(t.prefix):], box)
			t.segments = append(t.segments, webFragment{at, d, data})
			t.prefix = nil
		case "sidx", "styp", "free", "emsg", "prft": // indexing and timed metadata
		default:
			return errWebFragment
		}
	}
	if len(t.pending) == 0 {
		t.pending = nil
	} else if cap(t.pending) > 4*len(t.pending) && cap(t.pending) > 128<<10 {
		t.pending = bytes.Clone(t.pending)
	}
	return nil
}

func (t *webTrack) span() (float64, float64) {
	if len(t.segments) == 0 {
		return 0, 0
	}
	last := t.segments[len(t.segments)-1]
	return t.segments[0].at, last.at + last.duration
}
func (t *webTrack) trim(now float64) {
	for len(t.segments) > 3 && t.segments[1].at < now-15 {
		t.segments[0] = webFragment{}
		t.segments = t.segments[1:]
		t.sequence++
	}
}
func (t *webTrack) playlist(name string) []byte {
	var out strings.Builder
	fmt.Fprintf(&out, "#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-TARGETDURATION:10\n#EXT-X-MEDIA-SEQUENCE:%d\n#EXT-X-START:TIME-OFFSET=0.01,PRECISE=YES\n#EXT-X-MAP:URI=\"%s.mp4\"\n", t.sequence, name)
	for i, seg := range t.segments {
		fmt.Fprintf(&out, "#EXTINF:%.6f,\n%s-%d.m4s\n", seg.duration, name, t.sequence+i)
	}
	if t.ended {
		out.WriteString("#EXT-X-ENDLIST\n")
	}
	return []byte(out.String())
}

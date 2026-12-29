package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xtls/xray-core/common/net/cnc"
	"github.com/xtls/xray-core/transport/pipe"
)

func TestIncrementalResponse(t *testing.T) {
	for _, kind := range []string{"image/png", "text/html", "text/event-stream"} {
		t.Run(kind, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			rd, wr := io.Pipe()
			defer rd.Close()
			defer wr.Close()
			tr := roundTripFunc(func(r *http.Request) (*http.Response, error) {
				f := fixture(r, kind, "")
				f.ContentLength = -1
				f.Body = rd
				return f, nil
			})
			first := make(chan struct{})
			var got bytes.Buffer
			prefix := "\ufeff<!doctype html>" + strings.Repeat("a", 3000)
			go func() {
				defer wr.Close()
				if _, err := io.WriteString(wr, prefix); err != nil {
					return
				}
				select {
				case <-first:
					io.WriteString(wr, "end")
				case <-ctx.Done():
				}
			}()
			headers := 0
			result, _ := fetchTo(ctx, tr, "GET", "https://example.invalid/", nil, nil, true, func(meta *response, b []byte) bool {
				if meta != nil {
					headers++
					return meta.Status == 200 && got.Len() == 0
				}
				if headers != 1 || len(b) > chunkSize {
					t.Fatal("chunk before metadata or too large")
				}
				if got.Len() == 0 {
					close(first)
				}
				got.Write(b)
				return true
			})
			want := []byte(prefix + "end")
			if kind == "text/html" {
				want = withPageResources(want, true)
			}
			if result.Error != "" || !bytes.Equal(got.Bytes(), want) {
				t.Fatalf("missing incremental data: %v %d", result, got.Len())
			}
		})
	}
}
func TestStreamLimitAndCancel(t *testing.T) {
	for _, length := range []int64{-1, maxResource + 1} {
		tr := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			f := fixture(r, "image/png", strings.Repeat("x", maxResource+1))
			f.ContentLength = length
			return f, nil
		})
		total := 0
		out, _ := fetchTo(context.Background(), tr, "GET", "https://example.invalid/", nil, nil, true, func(_ *response, b []byte) bool { total += len(b); return true })
		if out.Error != tooLarge || total > maxResource || (length > 0 && total != 0) {
			t.Fatal(out, total)
		}
	}
	calls := 0
	err := streamResource(context.Background(), strings.NewReader(strings.Repeat("a", 2*chunkSize)), false, false, func(*response, []byte) bool { calls++; return false })
	if err == nil || calls != 1 {
		t.Fatal("sink cancellation ignored")
	}
}
func TestStaticCachePolicy(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	h := http.Header{"Cache-Control": {"public, max-age=200, immutable"}, "Age": {"10"}, "Date": {now.Format(http.TimeFormat)}}
	if publicLifetime(h, "text/css", now) != 190 || publicLifetime(h, "text/html", now) != 0 {
		t.Fatal("invalid cache lifetime")
	}
	for k, v := range map[string]string{"Cache-Control": "public, max-age=200, no-store", "Vary": "Cookie", "Set-Cookie": "session=1", "Age": "300", "Date": now.Add(-time.Hour).Format(http.TimeFormat)} {
		test := h.Clone()
		test.Set(k, v)
		if publicLifetime(test, "text/css", now) != 0 {
			t.Fatal(k)
		}
	}
	for _, key := range []string{"Cookie", "Range", "Authorization", "If-None-Match", "Origin"} {
		r, _ := http.NewRequest("GET", "https://example.invalid/a.js", nil)
		if !cacheRequest(r) {
			t.Fatal("not eligible")
		}
		r.Header.Set(key, "x")
		if cacheRequest(r) {
			t.Fatal(key)
		}
	}
}

func TestUpgradeCancellationWithXrayPipe(t *testing.T) {
	remoteRead, clientWrite := pipe.New()
	clientRead, remoteWrite := pipe.New()
	defer remoteWrite.Close()
	tr := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		return cnc.NewConnection(cnc.ConnectionInputMulti(clientWrite), cnc.ConnectionOutputMulti(clientRead)), nil
	}}
	ch := make(chan error, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _, _, err := dialSocket(ctx, tr, "ws://example.invalid/", nil, nil); ch <- err }()
	buf, err := remoteRead.ReadMultiBufferTimeout(time.Second)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range buf {
		b.Release()
	}
	cancel()
	select {
	case err := <-ch:
		if err == nil {
			t.Fatal("upgrade succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("blocked waiting for upgrade after cancellation")
	}
}

func TestStreamFallbackAndReuse(t *testing.T) {
	for _, valid := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var hls, mp4 atomic.Int32
		tr := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Host {
			case "www.youtube.com":
				return fixture(r, "application/json", strings.Replace(sampleStream, `"hlsManifestUrl"`, `"formats":[{"url":"https://r1.googlevideo.com/ok.mp4","height":360,"mimeType":"video/mp4; codecs=avc1, mp4a"}],"hlsManifestUrl"`, 1)), nil
			case "manifest.googlevideo.com":
				hls.Add(1)
				key := ""
				if !valid {
					key = "#EXT-X-KEY:METHOD=AES-128,URI=\"key\"\n"
				}
				return fixture(r, "application/x-mpegurl", "#EXTM3U\n"+key+"#EXTINF:5,\nclip.ts\n#EXT-X-ENDLIST\n"), nil
			case "r1.googlevideo.com":
				mp4.Add(1)
				return fixture(r, "video/mp4", "0000ftypisom1234"), nil
			default:
				t.Error("unexpected host")
				return nil, errStream
			}
		})
		var options playbackOptions
		local, err := preparePlayback(ctx, tr, "https://youtu.be/"+sampleID, youtubeSession{}, &options)
		alternate := options.Backup
		if err != nil {
			t.Fatal(err)
		}
		body := playGet(t, local, "", 200)
		if hls.Load() != 1 {
			t.Fatal("fetched initial playlist twice")
		}
		if valid {
			if !strings.HasPrefix(body, "#EXTM3U") || mp4.Load() != 0 || !strings.HasSuffix(alternate, ".mp4") || !strings.Contains(playGet(t, alternate, "", 200), "ftyp") {
				t.Fatal("bad alternate", alternate)
			}
		} else if alternate != "" || !strings.Contains(body, "ftyp") || mp4.Load() != 2 {
			t.Fatal("did not probe and select MP4")
		}
		cancel()
	}
}
func TestLiveWindowEviction(t *testing.T) {
	p := &playback{root: "http://127.0.0.1/"}
	base, _ := url.Parse("https://example.invalid/live.m3u8")
	var old string
	for i := 0; i < 100; i++ {
		body := fmt.Sprintf("#EXTM3U\n#EXT-X-MAP:URI=\"init.mp4\"\n#EXTINF:1,\n%d.ts\n", i)
		b, err := p.playlist(base, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			old = strings.Split(string(b), "\n")[3]
		}
		if i < 3 && p.resources[old].address == "" {
			t.Fatal("premature eviction")
		}
	}
	if len(p.resources) != 4 || len(p.paths) != 4 || len(p.refs) != 4 || p.resources[old].address != "" {
		t.Fatal("live entries not bounded or recycled path", p.resources)
	}
	_, err := p.playlist(base, strings.NewReader("#EXTM3U\npartial.ts\n#EXT-X-KEY:METHOD=AES-128"))
	if err == nil || len(p.resources) != 4 {
		t.Fatal("failed rewrite left resources")
	}
}
func BenchmarkWebStream(b *testing.B) {
	for _, kind := range []string{"image/png", "text/html"} {
		for _, size := range []int{1 << 20, 10 << 20} {
			b.Run(fmt.Sprintf("%s/%dMiB", kind, size>>20), func(b *testing.B) {
				s := strings.Repeat("a", size)
				tr := roundTripFunc(func(r *http.Request) (*http.Response, error) {
					f := fixture(r, kind, s)
					f.ContentLength = int64(size)
					return f, nil
				})
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					n := 0
					out, _ := fetchTo(context.Background(), tr, "GET", "https://example.invalid/", nil, nil, true, func(_ *response, part []byte) bool { n += len(part); return true })
					if out.Error != "" || n < size {
						b.Fatal(out.Error)
					}
				}
			})
		}
	}
}

func TestMediaIdleAndRetry(t *testing.T) {
	rd, wr := io.Pipe()
	defer wr.Close()
	timer := idleReader{Reader: rd, cancel: func() { wr.CloseWithError(context.DeadlineExceeded) }, timeout: 30 * time.Millisecond}
	if _, err := timer.Read(make([]byte, 1)); err != context.DeadlineExceeded {
		t.Fatal("media read did not expire", err)
	}
	for status, expected := range map[int]int{503: 2, 403: 1, 429: 1} {
		attempts := 0
		p := &playback{client: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			attempts++
			f := fixture(r, "video/mp4", "")
			f.StatusCode = status
			return f, nil
		})}}
		req, _ := http.NewRequest("GET", "https://example.invalid/a.mp4", nil)
		res, err := p.requestMedia(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if attempts != expected {
			t.Fatal(status, attempts)
		}
	}
}

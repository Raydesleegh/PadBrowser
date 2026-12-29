package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"sync/atomic"
)

const maxDownload = 512 << 20

type progress struct {
	received atomic.Int64
	total    atomic.Int64
}

func (p *progress) Write(b []byte) (int, error) { p.received.Add(int64(len(b))); return len(b), nil }

// A transfer writes to a new staging file. Only the app chooses the path.
func download(ctx context.Context, tr http.RoundTripper, address, cookie, path string, p *progress) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil || req.URL.User != nil || req.URL.Hostname() == "" || (req.URL.Scheme != "https" && req.URL.Scheme != "http") {
		return errors.New("无效下载地址")
	}
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	client := http.Client{Transport: tr, CheckRedirect: func(next *http.Request, via []*http.Request) error {
		if len(via) > 10 || next.URL.User != nil || (next.URL.Scheme != "https" && next.URL.Scheme != "http") || (via[len(via)-1].URL.Scheme == "https" && next.URL.Scheme != "https") {
			return errors.New("invalid redirect")
		}
		next.Header.Del("Cookie")
		return nil
	}}
	res, err := client.Do(req)
	if err != nil {
		return errors.New("下载中断，请检查节点或网址")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return errors.New("下载失败：" + res.Status)
	}
	if res.ContentLength > maxDownload {
		return errors.New("文件超过 512 MiB")
	}
	p.total.Store(res.ContentLength)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errors.New("无法创建文件")
	}
	n, err := io.Copy(io.MultiWriter(f, p), io.LimitReader(res.Body, maxDownload+1))
	closeErr := f.Close()
	if err != nil || closeErr != nil || n > maxDownload || ctx.Err() != nil {
		os.Remove(path)
		if n > maxDownload {
			return errors.New("文件超过 512 MiB")
		}
		return errors.New("下载已取消或中断，请检查网络和存储空间")
	}
	return nil
}

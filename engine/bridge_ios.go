package main

/*
#include <stdlib.h>
*/
import "C"

import (
	"context"
	"encoding/json"
	"net/url"
	"sync"
	"time"
	"unsafe"

	xlog "github.com/xtls/xray-core/common/log"
)

type quietLog struct{}

func (quietLog) Handle(xlog.Message) {}
func init()                          { xlog.RegisterHandler(quietLog{}) }

var guard sync.Mutex
var current *session
var serialID uint64
var pending = map[uint64]context.CancelFunc{}

//export PBConfigure
func PBConfigure(uri *C.char) *C.char {
	var next *session
	if uri != nil {
		var err error
		next, err = start(C.GoString(uri))
		if err != nil {
			return C.CString(err.Error())
		}
	}
	guard.Lock()
	// Do not send queued requests under a newly selected identity.
	for n, cancel := range pending {
		if cancel != nil {
			cancel()
		}
		delete(pending, n)
	}
	old := current
	current = next
	guard.Unlock()
	if old != nil {
		old.close()
		closeSockets()
	}
	return nil
}

//export PBReserve
func PBReserve() C.ulonglong {
	guard.Lock()
	defer guard.Unlock()
	serialID++
	pending[serialID] = nil
	return C.ulonglong(serialID)
}

//export PBCancel
func PBCancel(n C.ulonglong) {
	guard.Lock()
	cancel := pending[uint64(n)]
	delete(pending, uint64(n))
	guard.Unlock()
	if cancel != nil {
		cancel()
	}
}

//export PBBlockedRequests
func PBBlockedRequests() C.ulonglong {
	return C.ulonglong(blockedRequests.Load())
}

//export PBFetch
func PBFetch(n C.ulonglong, method, address, fields *C.char, body unsafe.Pointer, size, blockAds C.int, output *unsafe.Pointer, length *C.int) *C.char {
	defer PBCancel(n)
	guard.Lock()
	s := current
	_, active := pending[uint64(n)]
	if !active || s == nil {
		guard.Unlock()
		return C.CString(`{"error":"请先配置代理节点"}`)
	}
	ctx, cancel := context.WithTimeout(s.ctx, 40*time.Second)
	pending[uint64(n)] = cancel
	guard.Unlock()
	defer cancel()
	var headers map[string]string
	if size < 0 || size > maxResource || json.Unmarshal([]byte(C.GoString(fields)), &headers) != nil {
		return C.CString(`{"error":"请求无效或正文过大"}`)
	}
	metadata, data := fetch(ctx, s.transport, C.GoString(method), C.GoString(address), headers, C.GoBytes(body, size), blockAds != 0)
	if len(data) > 0 {
		*output = C.CBytes(data)
		*length = C.int(len(data))
	}
	b, _ := json.Marshal(metadata)
	return C.CString(string(b))
}

var transfers = map[uint64]*progress{}

//export PBDownload
func PBDownload(n C.ulonglong, address, cookie, path *C.char) *C.char {
	defer PBCancel(n)
	guard.Lock()
	s := current
	_, active := pending[uint64(n)]
	if !active || s == nil {
		guard.Unlock()
		return C.CString("节点未配置或下载已取消")
	}
	ctx, cancel := context.WithTimeout(s.ctx, 45*time.Minute)
	p := &progress{}
	pending[uint64(n)] = cancel
	transfers[uint64(n)] = p
	guard.Unlock()
	defer cancel()
	defer func() { guard.Lock(); delete(transfers, uint64(n)); guard.Unlock() }()
	if err := download(ctx, s.transport, C.GoString(address), C.GoString(cookie), C.GoString(path), p); err != nil {
		return C.CString(err.Error())
	}
	return nil
}

//export PBProgress
func PBProgress(n C.ulonglong, total *C.longlong) C.longlong {
	guard.Lock()
	p := transfers[uint64(n)]
	guard.Unlock()
	if p == nil {
		return 0
	}
	*total = C.longlong(p.total.Load())
	return C.longlong(p.received.Load())
}

//export PBParseLinks
func PBParseLinks(input *C.char) *C.char {
	out, _ := json.Marshal(parseLinks(C.GoString(input)))
	return C.CString(string(out))
}

//export PBIsYouTubeVideo
func PBIsYouTubeVideo(address *C.char) C.int {
	u, err := url.Parse(C.GoString(address))
	if err == nil && youtubeID(u) != "" {
		return 1
	}
	return 0
}

//export PBStartPlayback
func PBStartPlayback(n C.ulonglong, address, cookie, agent *C.char, verify *C.int) *C.char {
	guard.Lock()
	s := current
	_, active := pending[uint64(n)]
	if !active || s == nil {
		guard.Unlock()
		PBCancel(n)
		return C.CString("请先选择节点")
	}
	ctx, cancel := context.WithCancel(s.ctx)
	pending[uint64(n)] = cancel
	guard.Unlock()
	// Keep this reservation until dismissal, cancellation or a node change.
	session := youtubeSession{cookie: C.GoString(cookie), agent: C.GoString(agent)}
	local, err := startPlayback(ctx, s.transport, C.GoString(address), session)
	if err == errYouTubeLogin {
		*verify = 1
	}
	if err != nil {
		PBCancel(n)
		return C.CString(err.Error())
	}
	return C.CString(local)
}

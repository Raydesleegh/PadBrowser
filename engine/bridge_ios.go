package main

/*
#include <stdlib.h>
extern int PBReceive(void *owner, int headers, void *bytes, int length);
*/
import "C"

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"runtime"
	"runtime/debug"
	"sync"
	"time"
	"unsafe"

	xlog "github.com/xtls/xray-core/common/log"
)

type quietLog struct{}

func (quietLog) Handle(xlog.Message) {}
func init() {
	xlog.RegisterHandler(quietLog{})
	// Soft Go runtime target, not an application RSS cap.
	debug.SetMemoryLimit(64 << 20)
}

var guard sync.Mutex
var current *session
var serialID uint64
var webIDs = map[uint64]bool{}
var pending = map[uint64]context.CancelFunc{}
var playbackControls = map[uint64]playbackOptions{}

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
		delete(playbackControls, n)
		delete(webIDs, n)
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
	delete(playbackControls, uint64(n))
	delete(webIDs, uint64(n))
	guard.Unlock()
	if cancel != nil {
		cancel()
	}
}

//export PBBlockedRequests
func PBBlockedRequests() C.ulonglong {
	return C.ulonglong(blockedRequests.Load())
}

//export PBReserveWeb
func PBReserveWeb() C.ulonglong {
	guard.Lock()
	defer guard.Unlock()
	if current == nil {
		return 0
	}
	serialID++
	pending[serialID] = nil
	webIDs[serialID] = true
	return C.ulonglong(serialID)
}

//export PBClearWeb
func PBClearWeb() {
	guard.Lock()
	for n := range webIDs {
		if cancel := pending[n]; cancel != nil {
			cancel()
		}
		delete(pending, n)
		delete(playbackControls, n)
		delete(webIDs, n)
	}
	guard.Unlock()
	closeSockets()
}

//export PBMemoryWarning
func PBMemoryWarning() {
	guard.Lock()
	s := current
	guard.Unlock()
	if s != nil {
		s.transport.CloseIdleConnections()
	}
	debug.FreeOSMemory()
}

//export PBStats
func PBStats() *C.char {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return C.CString(fmt.Sprintf("网页网络请求：%d（HTTP/2：%d）\n网页传输到 WebKit：%.1f MiB\nGo 堆：%.1f MiB（不含 WebKit）", webRequests.Load(), h2Requests.Load(), float64(webBytes.Load())/(1<<20), float64(m.HeapAlloc)/(1<<20)))
}

//export PBFetch
func PBFetch(n C.ulonglong, method, address, fields *C.char, body unsafe.Pointer, size, blockAds C.int, owner unsafe.Pointer) *C.char {
	defer PBCancel(n)
	guard.Lock()
	s := current
	if !webIDs[uint64(n)] || s == nil {
		guard.Unlock()
		return C.CString("节点不可用或请求已取消")
	}
	ctx, cancel := context.WithTimeout(s.ctx, 40*time.Second)
	pending[uint64(n)] = cancel
	guard.Unlock()
	defer cancel()
	var headers map[string]string
	if size < 0 || size > maxResource || json.Unmarshal([]byte(C.GoString(fields)), &headers) != nil {
		return C.CString("请求无效或正文过大")
	}
	send := func(meta *response, data []byte) bool {
		if ctx.Err() != nil {
			return false
		}
		var head C.int
		if meta != nil {
			data, _ = json.Marshal(meta)
			head = 1
		} else {
			webBytes.Add(uint64(len(data)))
		}
		// Borrow pointer-free bytes only for the duration of this synchronous call.
		return C.PBReceive(owner, head, unsafe.Pointer(unsafe.SliceData(data)), C.int(len(data))) != 0
	}
	out, data := fetchTo(ctx, s.transport, C.GoString(method), C.GoString(address), headers, C.GoBytes(body, size), blockAds != 0, send)
	if out.Error != "" {
		return C.CString(out.Error)
	}
	if out.Status != 0 && (!send(&out, nil) || !sendChunks(send, data)) {
		return C.CString(interrupted)
	}
	return nil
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

//export PBVideoID
func PBVideoID(address *C.char) *C.char {
	u, err := url.Parse(C.GoString(address))
	if err != nil {
		return nil
	}
	id := youtubeID(u)
	if id == "" {
		return nil
	}
	return C.CString(id)
}

//export PBStartPlayback
func PBStartPlayback(n C.ulonglong, address, cookie, mobileCookie, agent, snapshot *C.char, verify *C.int, details **C.char) *C.char {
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
	session := youtubeSession{cookie: C.GoString(cookie), mobileCookie: C.GoString(mobileCookie), agent: C.GoString(agent), snapshot: C.GoString(snapshot)}
	var options playbackOptions
	local, err := preparePlayback(ctx, s.transport, C.GoString(address), session, &options)
	if err == errYouTubeLogin {
		*verify = 1
	}
	if err != nil {
		PBCancel(n)
		return C.CString(err.Error())
	}
	if options.check != nil {
		guard.Lock()
		if _, active := pending[uint64(n)]; active {
			playbackControls[uint64(n)] = options
		}
		guard.Unlock()
	}
	data, _ := json.Marshal(options)
	*details = C.CString(string(data))
	return C.CString(local)
}

//export PBFindHD
func PBFindHD(n C.ulonglong, cookie, mobileCookie, snapshot *C.char) *C.char {
	guard.Lock()
	controls := playbackControls[uint64(n)]
	search := controls.search
	if search != nil {
		controls.search = nil
		playbackControls[uint64(n)] = controls
	}
	guard.Unlock()
	if search == nil {
		return nil
	}
	session := youtubeSession{cookie: C.GoString(cookie), mobileCookie: C.GoString(mobileCookie), snapshot: C.GoString(snapshot)}
	data, _ := json.Marshal(search(session))
	return C.CString(string(data))
}

//export PBCheckQuality
func PBCheckQuality(n C.ulonglong, height C.int, seconds C.double) *C.char {
	guard.Lock()
	check := playbackControls[uint64(n)].check
	guard.Unlock()
	if check == nil {
		return C.CString("播放已结束")
	}
	if err := check(int(height), float64(seconds)); err != nil {
		return C.CString(err.Error())
	}
	return nil
}

func currentWeb(n C.ulonglong) *webInput {
	guard.Lock()
	defer guard.Unlock()
	return playbackControls[uint64(n)].web
}

//export PBWebBegin
func PBWebBegin(n C.ulonglong, height C.int) *C.char {
	if s := currentWeb(n); s != nil {
		if target := s.begin(int(height)); target != nil {
			data, _ := json.Marshal(target)
			return C.CString(string(data))
		}
	}
	return nil
}

//export PBWebClock
func PBWebClock(n C.ulonglong, seconds C.double) C.double {
	if s := currentWeb(n); s != nil {
		return C.double(s.clock(float64(seconds)))
	}
	return -2
}

//export PBWebStop
func PBWebStop(n C.ulonglong) {
	if s := currentWeb(n); s != nil {
		s.close()
	}
}

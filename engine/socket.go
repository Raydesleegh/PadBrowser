package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// UIWebView's native socket does not use NSURLProtocol. A same-origin XHR
// adapter sends frames via the active transport instead. No loopback port.
//
//go:embed socket.js
var script []byte

//go:embed youtube.js
var youtubeTaps []byte

// Leave media capability detection to WebKit during initial playback.
// The native quality chooser loads the bundled webmedia.js on demand.
var youtubeAdapter = append(append([]byte(nil), youtubeTaps...), script...)

const socketPath = "/.padbrowser/socket/"

type frame struct {
	Kind int    `json:"kind"`
	Data []byte `json:"data"`
}
type socket struct {
	origin string
	conn   *websocket.Conn
	frames chan frame
	done   chan struct{}
	write  sync.Mutex
	timer  *time.Timer
}

var sockets = struct {
	sync.Mutex
	items map[string]*socket
}{items: map[string]*socket{}}

func (s *socket) stop(id string) {
	sockets.Lock()
	if sockets.items[id] != s {
		sockets.Unlock()
		return
	}
	delete(sockets.items, id)
	close(s.done)
	s.timer.Stop()
	sockets.Unlock()
	// Abort blocked TLS writes without waiting for close_notify on a pipe
	// that cannot enforce write deadlines.
	if tlsConn, ok := s.conn.UnderlyingConn().(*tls.Conn); ok {
		tlsConn.NetConn().Close()
	} else {
		s.conn.Close()
	}
}
func (s *socket) read() {
	defer close(s.frames)
	s.conn.SetReadLimit(1 << 20)
	for {
		k, b, e := s.conn.ReadMessage()
		if e != nil {
			return
		}
		select {
		case s.frames <- frame{k, b}:
		case <-s.done:
			return
		}
	}
}

func socketReply(code int, value any) (response, []byte) {
	b, _ := json.Marshal(value)
	return response{Status: code, Headers: map[string]string{"Content-Type": "application/json", "Cache-Control": "no-store"}}, b
}
func socketRequest(ctx context.Context, tr http.RoundTripper, r *http.Request, body []byte) (response, []byte) {
	op := strings.TrimPrefix(r.URL.Path, socketPath)
	if op == "media" {
		return webMediaRequest(r, body)
	}
	if op == "adapter.js" && r.Method == "GET" {
		adapter := script
		if youtubeHost(filterHost(r.URL)) {
			adapter = youtubeAdapter
		}
		return response{Status: 200, Headers: map[string]string{"Content-Type": "application/javascript", "Cache-Control": "no-store"}}, adapter
	}
	transport, ok := tr.(*http.Transport)
	origin := r.URL.Scheme + "://" + r.URL.Host
	if !ok || transport.DialContext == nil || r.Method != "POST" || r.Header.Get("X-Pad-Socket") != "1" || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != origin) || len(body) > 1<<20 {
		return socketReply(403, nil)
	}
	if op == "open" {
		var req struct {
			URL       string
			Protocols []string
		}
		if json.Unmarshal(body, &req) != nil {
			return socketReply(400, nil)
		}
		dest, err := url.Parse(req.URL)
		if err != nil || dest.User != nil || dest.Fragment != "" || dest.Host != r.URL.Host || dest.Scheme != "ws"+r.URL.Scheme[4:] {
			return socketReply(403, nil)
		}
		h := http.Header{"Origin": {origin}}
		if c := r.Header.Get("Cookie"); c != "" {
			h.Set("Cookie", c)
		}
		conn, res, err := dialSocket(ctx, transport, req.URL, h, req.Protocols)
		if res != nil {
			res.Body.Close()
		}
		if err != nil {
			return socketReply(502, nil)
		}
		var token [16]byte
		if _, err = rand.Read(token[:]); err != nil {
			conn.Close()
			return socketReply(500, nil)
		}
		id := hex.EncodeToString(token[:])
		sock := &socket{origin: origin, conn: conn, frames: make(chan frame, 2), done: make(chan struct{})}
		sockets.Lock()
		if ctx.Err() != nil || len(sockets.items) >= 6 {
			sockets.Unlock()
			conn.Close()
			return socketReply(429, nil)
		}
		sockets.items[id] = sock
		sock.timer = time.AfterFunc(45*time.Second, func() { sock.stop(id) })
		sockets.Unlock()
		go sock.read()
		return socketReply(200, map[string]string{"id": id, "protocol": conn.Subprotocol()})
	}
	id := r.URL.Query().Get("id")
	sockets.Lock()
	sock := sockets.items[id]
	if sock == nil || sock.origin != origin {
		sockets.Unlock()
		return socketReply(404, nil)
	}
	sock.timer.Reset(45 * time.Second)
	sockets.Unlock()
	switch op {
	case "close":
		sock.stop(id)
	case "send":
		kind := websocket.TextMessage
		if r.URL.Query().Get("binary") == "1" {
			kind = websocket.BinaryMessage
		}
		sock.write.Lock()
		write, cancel := context.WithTimeout(ctx, 12*time.Second)
		stop := context.AfterFunc(write, func() { sock.stop(id) })
		err := write.Err()
		if err == nil {
			err = sock.conn.WriteMessage(kind, body)
		}
		stop()
		cancel()
		sock.write.Unlock()
		if err != nil {
			sock.stop(id)
			return socketReply(502, nil)
		}
	case "poll":
		// iOS runs these on a dedicated queue, not the four page workers.
		timer := time.NewTimer(8 * time.Second)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return socketReply(408, nil)
		case <-sock.done:
			return socketReply(410, nil)
		case <-timer.C:
		case f, open := <-sock.frames:
			if !open {
				sock.stop(id)
				return socketReply(410, nil)
			}
			batch := []frame{f}
			for len(batch) < 3 && len(f.Data) < 64<<10 {
				select {
				case f, open = <-sock.frames:
					if !open {
						return socketReply(200, batch)
					}
					batch = append(batch, f)
				default:
					return socketReply(200, batch)
				}
			}
			return socketReply(200, batch)
		}
	case "read":
		select {
		case f, open := <-sock.frames:
			if !open {
				sock.stop(id)
				return socketReply(410, nil)
			}
			return socketReply(200, f)
		default:
		}
	default:
		return socketReply(404, nil)
	}
	return socketReply(200, nil)
}
func closeSockets() {
	sockets.Lock()
	items := make(map[string]*socket)
	for id, s := range sockets.items {
		items[id] = s
	}
	sockets.Unlock()
	for id, s := range items {
		s.stop(id)
	}
}

// core.Dial returns a pipe whose deadline setters are no-ops. Explicitly
// interrupt the HTTP upgrade, then detach before cancelling the open request.
func dialSocket(parent context.Context, tr *http.Transport, address string, h http.Header, protocols []string) (*websocket.Conn, *http.Response, error) {
	ctx, cancel := context.WithTimeout(parent, 12*time.Second)
	defer cancel()
	// Clone synchronizes with net/http's lazy HTTP/2 configuration. Never
	// negotiate h2 for the separate WebSocket HTTP/1.1 upgrade connection.
	cfg := tr.Clone().TLSClientConfig
	if cfg != nil {
		cfg.NextProtos = []string{"http/1.1"}
	}
	var detach func() bool
	d := websocket.Dialer{TLSClientConfig: cfg, Subprotocols: protocols, NetDialContext: func(c context.Context, network, addr string) (net.Conn, error) {
		conn, err := tr.DialContext(c, network, addr)
		if err == nil {
			detach = context.AfterFunc(ctx, func() { conn.Close() })
		}
		return conn, err
	}}
	conn, res, err := d.DialContext(ctx, address, h)
	if detach != nil {
		detach()
	}
	if ctx.Err() != nil {
		if conn != nil {
			conn.Close()
		}
		return nil, res, ctx.Err()
	}
	return conn, res, err
}

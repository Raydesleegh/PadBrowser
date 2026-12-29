package main

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/xtls/xray-core/app/proxyman"
	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/protocol"
	"github.com/xtls/xray-core/common/serial"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/proxy/freedom"
	"github.com/xtls/xray-core/proxy/vless"
	"github.com/xtls/xray-core/proxy/vless/inbound"
	"github.com/xtls/xray-core/transport/internet"
	"github.com/xtls/xray-core/transport/internet/reality"
)

const id = "10000000-0000-4000-8000-000000000001"
const link = "vless://" + id + "@127.0.0.1:443?type=tcp&security=reality&flow=xtls-rprx-vision&sni=example.org&sid=abcd&pbk="

func TestNode(t *testing.T) {
	valid := link + strings.Repeat("A", 43)
	for _, bad := range []string{"", link, "https://example.org", strings.Replace(valid, "tcp", "grpc", 1), strings.Replace(valid, "abcd", "abc", 1), strings.Replace(valid, "reality", "tls", 1), strings.Replace(valid, id, "not-an-id", 1), valid + "&encryption=unsupported"} {
		if _, err := config(bad); err == nil {
			t.Error("accepted invalid link")
		}
	}
	for _, v := range []string{valid, strings.Replace(valid, "127.0.0.1", "[::1]", 1), strings.Replace(valid, "xtls-rprx-vision", "", 1)} {
		s, err := start(v)
		if err != nil {
			t.Fatal(err)
		}
		s.close()
	}
}

// All three endpoints are local: a TLS handshake site, the VLESS server and
// the destination website. The application itself includes no server or direct proxy.
func TestTunnel(t *testing.T) {
	site := httptest.NewUnstartedServer(http.NotFoundHandler())
	site.EnableHTTP2 = true
	site.TLS = &tls.Config{CurvePreferences: []tls.CurveID{tls.X25519}}
	site.StartTLS()
	defer site.Close()
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := uint32(l.Addr().(*net.TCPAddr).Port)
	l.Close()
	uri := strings.Replace(link, "443?", fmt.Sprintf("%d?", port), 1) + base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes())
	cfg, err := config(uri)
	if err != nil {
		t.Fatal(err)
	}
	sec := serial.ToTypedMessage(&reality.Config{Type: "tcp", Dest: site.Listener.Addr().String(), ServerNames: []string{"example.org"}, PrivateKey: key.Bytes(), ShortIds: [][]byte{{0xab, 0xcd, 0, 0, 0, 0, 0, 0}}})
	receiver := &proxyman.ReceiverConfig{Listen: xnet.NewIPOrDomain(xnet.LocalHostIP), PortList: &xnet.PortList{Range: []*xnet.PortRange{{From: port, To: port}}}, StreamSettings: &internet.StreamConfig{ProtocolName: "tcp", SecurityType: sec.Type, SecuritySettings: []*serial.TypedMessage{sec}}}
	account := &vless.Account{Id: id, Flow: "xtls-rprx-vision"}
	in := &inbound.Config{Decryption: "none", Clients: []*protocol.User{{Account: serial.ToTypedMessage(account)}}}
	cfg.Inbound = []*core.InboundHandlerConfig{{ReceiverSettings: serial.ToTypedMessage(receiver), ProxySettings: serial.ToTypedMessage(in)}}
	cfg.Outbound = []*core.OutboundHandlerConfig{{ProxySettings: serial.ToTypedMessage(&freedom.Config{})}}
	server, err := core.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err = server.Start(); err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	s, err := start(uri)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	destination := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 2 {
			t.Error("HTTP/2 not negotiated through tunnel")
		}
		if r.Header.Get("Proxy-Authorization") != "" {
			t.Error("leaked proxy credentials")
		}
		w.Header().Add("Set-Cookie", "a=b")
		w.Header().Add("Set-Cookie", "c=d")
		w.Header().Set("Location", "/next")
		w.WriteHeader(302)
		fmt.Fprint(w, "proxied")
	}))
	destination.EnableHTTP2 = true
	destination.StartTLS()
	defer destination.Close()
	roots := x509.NewCertPool()
	roots.AddCert(destination.Certificate())
	s.transport.TLSClientConfig = &tls.Config{RootCAs: roots}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	res, data := fetch(ctx, s.transport, "GET", destination.URL, map[string]string{"Proxy-Authorization": "secret"}, nil, true)
	if res.Status != 302 || string(data) != "proxied" || len(res.Cookies) != 2 || res.Headers["Location"] != "/next" {
		t.Fatalf("bad response: %+v", res)
	}
}

func TestClipboardNodes(t *testing.T) {
	first := link + strings.Repeat("A", 43) + "&encryption=none&headerType=none&fp=chrome"
	second := strings.Replace(first, "127.0.0.1:443", "example.net:8443", 1)
	r := parseLinks("\ufeff" + first + "#%F0%9F%8C%8F%20%E8%8A%82%E7%82%B9%2001\r\n" + first + "#new\nblah\n" + second + "\n")
	if r.Added != 2 || r.Duplicates != 1 || r.Invalid != 1 || r.Nodes[0].Title != "🌏 节点 01" || r.Nodes[1].Endpoint != "example.net:8443" || r.Nodes[1].Title != "example.net" {
		t.Fatal("invalid clipboard parsing")
	}
}

func TestNoFallback(t *testing.T) {
	hits := make(chan bool, 1)
	website := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case hits <- true:
		default:
		}
	}))
	defer website.Close()
	dead, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := dead.Addr().String()
	dead.Close()
	s, err := start(strings.Replace(link, "127.0.0.1:443", address, 1) + strings.Repeat("A", 43))
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	res, _ := fetch(ctx, s.transport, "GET", website.URL, nil, nil, true)
	if res.Error == "" || len(hits) > 0 {
		t.Fatal("request did not fail closed")
	}
}

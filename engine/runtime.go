package main

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/xtls/xray-core/app/dispatcher"
	"github.com/xtls/xray-core/app/proxyman"
	_ "github.com/xtls/xray-core/app/proxyman/inbound"
	_ "github.com/xtls/xray-core/app/proxyman/outbound"
	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/protocol"
	"github.com/xtls/xray-core/common/serial"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/proxy/vless"
	"github.com/xtls/xray-core/proxy/vless/outbound"
	"github.com/xtls/xray-core/transport/internet"
	"github.com/xtls/xray-core/transport/internet/reality"
	_ "github.com/xtls/xray-core/transport/internet/tcp"
)

func main() {}

var uuid = regexp.MustCompile(`(?i)^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$`)
var domain = regexp.MustCompile(`(?i)^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`)

// Accept one share link, never a subscription or an arbitrary Xray configuration.
func config(link string) (*core.Config, error) {
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil || u.Scheme != "vless" || u.User == nil || !uuid.MatchString(u.User.String()) || (u.Path != "" && u.Path != "/") {
		return nil, errors.New("请粘贴单条 vless:// 链接，检查 UUID")
	}
	port, err := strconv.ParseUint(u.Port(), 10, 16)
	if err != nil || port == 0 || (net.ParseIP(u.Hostname()) == nil && !domain.MatchString(u.Hostname())) {
		return nil, errors.New("请检查节点地址和端口")
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil || q.Get("security") != "reality" || !domain.MatchString(q.Get("sni")) {
		return nil, errors.New("需要 security=reality 和有效的 sni")
	}
	if v := q.Get("type"); v != "" && v != "tcp" && v != "raw" {
		return nil, errors.New("仅支持 TCP / RAW 传输，不支持 gRPC、WS 或 XHTTP")
	}
	for _, k := range []string{"encryption", "headerType"} {
		if v := q.Get(k); v != "" && v != "none" {
			return nil, errors.New("仅支持 encryption=none 和无伪装头的 TCP")
		}
	}
	flow := q.Get("flow")
	if flow != "" && flow != "xtls-rprx-vision" {
		return nil, errors.New("flow 只能是 xtls-rprx-vision 或空")
	}
	key, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(q.Get("pbk"), "="))
	if err != nil || len(key) != 32 {
		return nil, errors.New("pbk 必须是 Reality 客户端公钥")
	}
	sid := make([]byte, 8)
	if len(q.Get("sid")) > 16 {
		return nil, errors.New("sid 最多 16 位十六进制字符")
	}
	if _, err := hex.Decode(sid, []byte(q.Get("sid"))); err != nil {
		return nil, errors.New("sid 必须为偶数位十六进制字符")
	}
	fp := strings.ToLower(q.Get("fp"))
	switch fp {
	case "":
		fp = "chrome"
	case "chrome", "firefox", "safari", "ios", "edge":
	default:
		return nil, errors.New("不支持此 fp 指纹，请使用 chrome")
	}
	sec := serial.ToTypedMessage(&reality.Config{Fingerprint: fp, ServerName: q.Get("sni"), PublicKey: key, ShortId: sid, SpiderX: "/", SpiderY: make([]int64, 10)})
	sender := &proxyman.SenderConfig{StreamSettings: &internet.StreamConfig{
		ProtocolName: "tcp", SecurityType: sec.Type, SecuritySettings: []*serial.TypedMessage{sec},
	}}
	account := &vless.Account{Id: u.User.String(), Flow: flow, Encryption: "none"}
	proxy := &outbound.Config{Vnext: []*protocol.ServerEndpoint{{
		Address: xnet.NewIPOrDomain(xnet.ParseAddress(u.Hostname())), Port: uint32(port),
		User: []*protocol.User{{Account: serial.ToTypedMessage(account)}},
	}}}
	return &core.Config{
		App:      []*serial.TypedMessage{serial.ToTypedMessage(&dispatcher.Config{}), serial.ToTypedMessage(&proxyman.InboundConfig{}), serial.ToTypedMessage(&proxyman.OutboundConfig{})},
		Outbound: []*core.OutboundHandlerConfig{{SenderSettings: serial.ToTypedMessage(sender), ProxySettings: serial.ToTypedMessage(proxy)}},
	}, nil
}

type session struct {
	ctx       context.Context
	cancel    context.CancelFunc
	core      *core.Instance
	transport *http.Transport
}

func start(link string) (*session, error) {
	cfg, err := config(link)
	if err != nil {
		return nil, err
	}
	instance, err := core.New(cfg)
	if err != nil {
		return nil, errors.New("代理核心初始化失败")
	}
	if err = instance.Start(); err != nil {
		instance.Close()
		return nil, errors.New("代理核心启动失败")
	}
	ctx, cancel := context.WithCancel(context.Background())
	// No local listener, direct outbound, system proxy, or client-side target DNS.
	transport := &http.Transport{
		DialContext: func(dial context.Context, network, address string) (net.Conn, error) {
			if err := dial.Err(); err != nil {
				return nil, err
			}
			target, err := xnet.ParseDestination("tcp:" + address)
			if err != nil || !target.IsValid() || target.Address.String() == "v1.mux.cool" {
				return nil, errors.New("invalid target")
			}
			// A pooled connection must outlive net/http's transient dial context.
			return core.Dial(ctx, instance, target)
		},
		TLSHandshakeTimeout: 15 * time.Second, ResponseHeaderTimeout: 25 * time.Second,
		ForceAttemptHTTP2: true, IdleConnTimeout: 60 * time.Second,
		MaxIdleConns: 16, MaxIdleConnsPerHost: 4, MaxConnsPerHost: 4,
		MaxResponseHeaderBytes: 128 << 10,
	}
	return &session{ctx, cancel, instance, transport}, nil
}

func (s *session) close() {
	s.cancel()
	s.transport.CloseIdleConnections()
	s.core.Close()
}

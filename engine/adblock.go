package main

import (
	_ "embed"
	"net/url"
	"strings"
	"sync/atomic"
)

// These resources are served locally through NSURLProtocol. No remote rule
// downloads, injected third-party scripts or extra DNS lookups are needed.
//
//go:embed adblock.css
var adCSS []byte

//go:embed youtube.css
var youtubeCSS []byte

const adStylePath = "/.padbrowser/adblock.css"

var blockedRequests atomic.Uint64

// Only dedicated ad hosts belong here, never shared media or script CDNs.
var adHosts = map[string]bool{
	"doubleclick.net": true, "doubleclick.com": true, "googlesyndication.com": true,
	"googleadservices.com": true, "googletagservices.com": true, "adservice.google.com": true,
	"imasdk.googleapis.com": true, "admob.com": true,
	"amazon-adsystem.com": true, "serving-sys.com": true, "adnxs.com": true,
	"adsrvr.org": true, "adsymptotic.com": true, "ads-twitter.com": true,
	"ads.linkedin.com": true, "ads.yahoo.com": true, "adtechus.com": true,
	"advertising.com": true, "adform.net": true, "adroll.com": true,
	"bidr.io": true, "bidswitch.net": true, "casalemedia.com": true,
	"criteo.com": true, "criteo.net": true, "demdex.net": true,
	"indexww.com": true, "media.net": true, "openx.net": true,
	"outbrain.com": true, "pubmatic.com": true, "quantserve.com": true,
	"rubiconproject.com": true, "smartadserver.com": true, "taboola.com": true,
	"teads.tv": true, "yieldmo.com": true, "zedo.com": true,
	"ad-delivery.net": true,
	"cpro.baidu.com":  true, "pos.baidu.com": true, "union.baidu.com": true,
	"gdt.qq.com": true, "l.qq.com": true, "tanx.com": true,
	"ad.sina.com.cn": true,
	"ad.163.com":     true, "ads.sohu.com": true, "ad.xiaomi.com": true,
}

func filterHost(u *url.URL) string {
	return strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
}

func onDomain(host, domain string) bool {
	return host == domain || strings.HasSuffix(host, "."+domain)
}

func youtubeHost(host string) bool {
	return onDomain(host, "youtube.com") || onDomain(host, "youtube-nocookie.com") || host == "youtubei.googleapis.com"
}

func isAdRequest(host, path string) bool {
	// Walk whole labels: neither notdoubleclick.net nor a URL in a query
	// string should match doubleclick.net.
	for part := host; part != ""; {
		if adHosts[part] {
			return true
		}
		_, part, _ = strings.Cut(part, ".")
	}
	if youtubeHost(host) {
		for _, endpoint := range []string{"/pagead", "/api/stats/ads", "/get_midroll_info", "/youtubei/v1/player/ad_break", "/youtubei/v1/ads"} {
			if path == endpoint || strings.HasPrefix(path, endpoint+"/") {
				return true
			}
		}
	}
	return (host == "www.google.com" || host == "google.com") &&
		(path == "/aclk" || strings.HasPrefix(path, "/pagead/"))
}

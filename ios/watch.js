// Read the current video metadata and hide the page player while AVPlayer is docked.
(function (action, id) {
    'use strict';
    if (window !== window.top || location.protocol !== 'https:' ||
        !/^(www|m)\.youtube\.com$/.test(location.host) || location.pathname !== '/watch' ||
        new URL(location.href).searchParams.get('v') !== id) return 'changed';
    var player = document.getElementById('movie_player');
    var video = document.querySelector('#movie_player video, #player video, video.html5-main-video, ytm-player video');
    if (action === 'snapshot') {
        var info;
        try { info = player && player.getPlayerResponse && player.getPlayerResponse(); } catch (_) {}
        var initial = window.ytInitialPlayerResponse;
        if (!info || !info.videoDetails) {
            if (info && info.playabilityStatus && info.playabilityStatus.status !== 'OK') {
                return JSON.stringify({playabilityStatus:info.playabilityStatus}, ['playabilityStatus','status','reason']);
            }
            info = initial;
        }
        if (!info || !info.videoDetails || info.videoDetails.videoId !== id) return '';
        // The live player can expose only the selected MP4, while the initial
        // response still contains the master playlist or separate HD tracks.
        var stream = info.streamingData || {}, extra = {};
        if (initial && initial !== info && initial.videoDetails && initial.videoDetails.videoId === id &&
            initial.playabilityStatus && initial.playabilityStatus.status === 'OK' &&
            info.playabilityStatus && info.playabilityStatus.status === 'OK') {
            extra = initial.streamingData || {};
        }
        function combine(key, limit) {
            var list = [], seen = Object.create(null);
            [stream, extra].forEach(function (source) {
                (source[key] || []).slice(0, limit).forEach(function (f) {
                    if (!f || !f.url || seen[f.url]) return;
                    seen[f.url] = true;
                    list.push(f);
                });
            });
            // Keep metadata without a URL last; it must not displace usable tracks.
            return list.concat((stream[key] || []).slice(0,limit).filter(function(f){return f && !f.url;})).slice(0,limit);
        }
        var formats = combine('formats',32);
        // Some players only publish the resolved URL on the actual element.
        // Use only known muxed itags; a video-only track must not lose audio.
        var src = video && (video.src || video.currentSrc), manifest = stream.hlsManifestUrl || extra.hlsManifestUrl;
        if (src && src.length < 16384 && !(player && player.classList && player.classList.contains('ad-showing'))) {
            try {
                var u = new URL(src), tag = u.searchParams.get('itag');
                if (u.protocol === 'https:' && /\.googlevideo\.com$/.test(u.host)) {
                    if (u.pathname === '/videoplayback' && /^(18|22)$/.test(tag)) {
                        formats.unshift({url:src, height:tag === '18' ? 360 : 720, mimeType:'video/mp4; codecs="avc1, mp4a"'});
                    }
                    if (!manifest && u.pathname.indexOf('/api/manifest/hls') === 0) manifest = src;
                }
            } catch (_) {}
        }
        var data = JSON.stringify({videoDetails:{videoId:id}, playabilityStatus:info.playabilityStatus,
            streamingData:{hlsManifestUrl:manifest, formats:formats, adaptiveFormats:combine('adaptiveFormats',96)}},
            ['videoDetails','videoId','playabilityStatus','status','reason','streamingData','hlsManifestUrl','formats',
             'adaptiveFormats','url','height','mimeType','initRange','indexRange','start','end']);
        return data.length < 1048576 ? data : '';
    }
    if (action === 'restore') {
        var style = document.getElementById('pad-inline-style');
        if (style && style.tagName === 'STYLE') style.remove();
        return 'restored';
    }
    if (action !== 'dock') return '';
    if (!document.getElementById('pad-inline-style')) {
        var hide = document.createElement('style');
        hide.id = 'pad-inline-style';
        hide.textContent = '#player-container-outer,#player-container-id,#player-container,#movie_player{display:none!important}';
        document.head.appendChild(hide);
    }
    if (video) video.pause();
})

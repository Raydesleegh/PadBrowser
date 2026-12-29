// Route taps before the YouTube SPA changes history. A real top-level
// navigation reaches UIWebViewDelegate, which cancels it and starts AVPlayer.
(function () {
    'use strict';
    if (window !== window.top || window.__padVideoTaps ||
        !/(^|\.)youtube(?:-nocookie)?\.com\.?$/i.test(location.hostname)) return;
    window.__padVideoTaps = true;

    function videoID(href) {
        var url;
        try { url = new URL(href, location.href); } catch (_) { return ''; }
        if (!/^https?:$/.test(url.protocol) || url.username || url.password) return '';
        var parts = url.pathname.split('/');
        if (/^(www\.)?youtu\.be$/i.test(url.hostname)) return parts[1];
        if (!/(^|\.)youtube(?:-nocookie)?\.com\.?$/i.test(url.hostname)) return '';
        if (parts[1] === 'watch') return url.searchParams.get('v');
        if (/^(shorts|embed|live)$/.test(parts[1])) return parts[2];
        return '';
    }
    function play(e, id) {
        if (!id || !/^[A-Za-z0-9_-]{11}$/.test(id)) return;
        e.preventDefault();
        e.stopImmediatePropagation();
        lastTap = 0;
        location.assign('https://www.youtube.com/watch?v=' + id);
    }
    var lastTap = 0;
    window.addEventListener('click', function (e) {
        if (!e.isTrusted || e.button > 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
        var el = e.target;
        if (!el || !el.closest) return;
        lastTap = Date.now();
        var link = el.closest('a[href]');
        if (!link && !el.closest('button,[role="button"],input,textarea,[contenteditable]')) {
            var card = el.closest('ytd-video-renderer,ytd-rich-grid-media,yt-lockup-view-model,' +
                'ytm-video-with-context-renderer,ytm-video-renderer,ytm-compact-video-renderer,' +
                'ytm-shorts-lockup-view-model,ytd-reel-item-renderer');
            if (card) link = card.querySelector('a[href*="/watch?"],a[href*="/shorts/"],a[href*="/live/"]');
        }
        if (link) play(e, videoID(link.href));
    }, true);
    // Some mobile cards expose only a navigation endpoint, not an anchor.
    window.addEventListener('yt-navigate-start', function (e) {
        if (!lastTap || Date.now() - lastTap > 800) return;
        var ep = e.detail && e.detail.endpoint;
        var video = ep && (ep.watchEndpoint || ep.reelWatchEndpoint);
        if (video) play(e, video.videoId);
    }, true);
})();

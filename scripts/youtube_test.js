// Run with node scripts/youtube_test.js. Simulate capture-phase delivery on
// iOS WebKit without connecting to YouTube or installing a browser dependency.
'use strict';
const assert = require('node:assert/strict');
const vm = require('node:vm');
const adapter = require('node:fs').readFileSync(__dirname + '/../engine/youtube.js', 'utf8');
const events = {}, navigations = [];
const window = {addEventListener(type, fn, capture) {
    assert.equal(capture, true);
    assert.ok(!events[type], 'duplicate handler');
    events[type] = fn;
}};
window.top = window;
const location = {href:'https://m.youtube.com/results?search_query=test', hostname:'m.youtube.com',
    assign(url) { navigations.push(url); }};
const context = {URL, window, location};
vm.runInNewContext(adapter, context);
vm.runInNewContext(adapter, context);
const id = 'abcdefghI_0';
function click(href, trusted = true, card = false) {
    const target = {closest(selector) {
        if (card && selector.includes('ytm-video-renderer')) return {querySelector() {return {href};}};
        if (!card && selector === 'a[href]' && href) return {href};
        return null;
    }};
    const event = {target, isTrusted:trusted, button:0,
        preventDefault() {this.cancelled = true;}, stopImmediatePropagation() {this.stopped = true;}};
    events.click(event);
    return event;
}
for (const link of ['/watch?v=' + id + '&list=xxx', '/shorts/' + id, 'https://youtu.be/' + id,
    '/live/' + id, 'https://www.youtube.com/watch?v=' + id]) {
    const e = click(link);
    assert.ok(e.cancelled && e.stopped);
    assert.deepEqual(navigations.splice(0), ['https://www.youtube.com/watch?v=' + id]);
}
assert.ok(click('/watch?v=' + id, true, true).cancelled);
assert.equal(navigations.splice(0).length, 1);
for (const link of ['/channel/' + id, '/@news', '/watch?v=bad', 'https://notyoutube.com/watch?v=' + id]) {
    assert.ok(!click(link).cancelled);
}
assert.ok(!click('/watch?v=' + id, false).cancelled);
assert.equal(navigations.length, 0);
const nav = click(null);
nav.detail = {endpoint:{watchEndpoint:{videoId:id}}};
events['yt-navigate-start'](nav);
events['yt-navigate-start'](nav);
assert.deepEqual(navigations, ['https://www.youtube.com/watch?v=' + id]);
console.log('YouTube click routing passed');

// Exercise the bundled watch-page bridge with the same invocation as UIWebView.
{
    const source = require('node:fs').readFileSync(__dirname + '/../ios/watch.js','utf8');
    const href = new URL('https://m.youtube.com/watch?v=' + id);
    const video = {src:'https://r1.googlevideo.com/videoplayback?itag=18',pause(){this.paused=true;}};
    const info = {videoDetails:{videoId:id},playabilityStatus:{status:'OK'},streamingData:{
        adaptiveFormats:[{mimeType:'video/mp4', initRange:{start:'0',end:'100'},indexRange:{start:'101',end:'250'},signatureCipher:'excluded'}]},
        playerAds:['excluded']};
    const win = {};win.top=win;
    let style;
    const document = {
        querySelector:()=>video,
        getElementById:key=>key==='pad-inline-style'?style:{getPlayerResponse:()=>info},
        createElement:()=>({tagName:'STYLE',remove(){style=null;}}),
        head:{appendChild(node){style=node;}}
    };
    const env = {URL, location:href, window:win, document};
    const watch = action => vm.runInNewContext(source+'.apply(null,'+JSON.stringify([action,id])+')', env);
    info.streamingData.serverAbrStreamingUrl='https://r1.googlevideo.com/excluded';
    info.streamingData.adaptiveFormats[0].height=1080;
    const json = watch('snapshot');
    assert.ok(!json.includes('excluded'));
    const stream = JSON.parse(json).streamingData;
    assert.equal(stream.hasServerAbr,true);
    assert.equal(stream.hasSignedHD,true);
    assert.equal(stream.formats[0].url,video.src);
    assert.deepEqual(stream.adaptiveFormats[0].indexRange, {start:'101',end:'250'});
    const manifest = 'https://manifest.googlevideo.com/master.m3u8';
    const hd = {height:1080,url:'https://r1.googlevideo.com/hd',mimeType:'video/mp4; codecs=avc1'};
    win.ytInitialPlayerResponse = {videoDetails:{videoId:id},playabilityStatus:{status:'OK'},
        streamingData:{hlsManifestUrl:manifest,adaptiveFormats:[hd,hd]}};
    const combined = JSON.parse(watch('snapshot')).streamingData;
    assert.equal(combined.formats[0].height,360);
    assert.equal(combined.hlsManifestUrl,manifest);
    assert.deepEqual(combined.adaptiveFormats.filter(f=>f.url),[hd]);
    video.src='https://manifest.googlevideo.com/api/manifest/hls_variant/low';
    assert.equal(JSON.parse(watch('snapshot')).streamingData.hlsManifestUrl,manifest);
    video.src=stream.formats[0].url;
    win.ytInitialPlayerResponse.videoDetails.videoId='01234567890';
    assert.ok(!watch('snapshot').includes(manifest));
    win.ytInitialPlayerResponse.videoDetails.videoId=id;
    win.ytInitialPlayerResponse.playabilityStatus.status='LOGIN_REQUIRED';
    assert.ok(!watch('snapshot').includes(manifest));
    delete win.ytInitialPlayerResponse;
    win.ytplayer={bootstrapPlayerResponse:{videoDetails:{videoId:id},playabilityStatus:{status:'OK'},
        streamingData:{hlsManifestUrl:manifest,adaptiveFormats:[hd]}}};
    win.ytcfg={get(key){assert.equal(key,'LOGGED_IN');return true;}};
    const signedIn=JSON.parse(watch('snapshot'));
    assert.equal(signedIn.webSignedIn,true);
    assert.equal(signedIn.streamingData.hlsManifestUrl,manifest);
    win.ytplayer.bootstrapPlayerResponse.videoDetails.videoId='01234567890';
    assert.ok(!watch('snapshot').includes(manifest));
    delete win.ytplayer; delete win.ytcfg;
    // A stale src or blob must not hide the actual media selected by WebKit.
    video.currentSrc='https://manifest.googlevideo.com/api/manifest/hls_variant/master';
    assert.equal(JSON.parse(watch('snapshot')).streamingData.hlsManifestUrl,video.currentSrc);
    video.currentSrc='https://r1.googlevideo.com/videoplayback?itag=22';
    assert.equal(JSON.parse(watch('snapshot')).streamingData.formats[0].height,720);
    video.currentSrc='blob:https://m.youtube.com/player';
    video.querySelectorAll=()=>[{src:manifest,type:'application/vnd.apple.mpegurl'}];
    assert.equal(JSON.parse(watch('snapshot')).streamingData.hlsManifestUrl,manifest);
    video.querySelectorAll=()=>[{src:'https://example.invalid/video.m3u8',type:'application/x-mpegurl'}];
    assert.ok(!JSON.parse(watch('snapshot')).streamingData.hlsManifestUrl);
    delete video.currentSrc; delete video.querySelectorAll;
    info.videoDetails.videoId = '01234567890';assert.equal(watch('snapshot'),'');info.videoDetails.videoId=id;
    watch('dock');
    assert.ok(video.paused && style);
    assert.equal(video.src,stream.formats[0].url);
    watch('restore');assert.equal(style,null);
    href.search='?v=01234567890';assert.equal(watch('dock'),'changed');assert.equal(style,null);
    href.href='https://other.example/watch?v='+id;assert.equal(watch('snapshot'),'changed');
    console.log('YouTube inline snapshot, dock and restore passed');
}

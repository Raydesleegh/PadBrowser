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
    const local = 'http://127.0.0.1:41000/' + 'a'.repeat(48) + '/master.m3u8';
    const attrs = new Map();
    let video = {src:'https://r1.googlevideo.com/videoplayback?itag=18',
        setAttribute(k,v){attrs.set(k,v);}, removeAttribute(k){attrs.delete(k);if(k==='src')this.src='';},
        getAttribute:k=>attrs.get(k), hasAttribute:k=>attrs.has(k),
        load(){},pause(){this.paused=true;},play(){return {catch(fn){fn({name:'NotAllowedError'});}};}};
    const info = {videoDetails:{videoId:id},playabilityStatus:{status:'OK'},streamingData:{
        adaptiveFormats:[{mimeType:'video/mp4', initRange:{start:'0',end:'100'},indexRange:{start:'101',end:'250'},signatureCipher:'excluded'}]},
        playerAds:['excluded']};
    const win = {};win.top=win;
    const env = {URL, location:href, window:win, document:{querySelector:()=>video,getElementById:()=>({getPlayerResponse:()=>info})}};
    const watch = (action,url=local) => vm.runInNewContext(source+'.apply(null,'+JSON.stringify([action,id,url])+')', env);
    const json = watch('snapshot');
    assert.ok(!json.includes('excluded'));
    const stream = JSON.parse(json).streamingData;
    assert.equal(stream.formats[0].url,video.src);
    assert.deepEqual(stream.adaptiveFormats[0].indexRange, {start:'101',end:'250'});
    info.videoDetails.videoId = '01234567890';assert.equal(watch('snapshot'),'');info.videoDetails.videoId=id;
    assert.equal(watch('attach','https://r1.googlevideo.com/video.mp4'),'error');
    assert.equal(watch('attach'),'attached');assert.equal(video.src,local);assert.equal(watch('check'),'tap');
    video.readyState=3;assert.equal(watch('check'),'ready');
    video.error={};assert.equal(watch('check'),'error');
    assert.equal(watch('stop'),'stopped');assert.ok(video.paused);assert.equal(video.src,'');
    video=null;assert.equal(watch('attach'),'missing');
    href.search='?v=01234567890';assert.equal(watch('attach'),'changed');
    href.href='https://other.example/watch?v='+id;assert.equal(watch('snapshot'),'changed');
    console.log('YouTube watch player and relay checks passed');
}
{
    const location = new URL('https://www.youtube.com/watch?v=' + id);
    const window = {}; window.top=window;
    let style, paused=false;
    const document = {getElementById:key=>key==='pad-inline-style'?style:null,
        querySelector:()=>({pause(){paused=true;},hasAttribute:()=>false}),
        createElement:()=>({tagName:'STYLE',remove(){style=null;}}),head:{appendChild(node){style=node;}}};
    const watch = vm.runInNewContext(require('node:fs').readFileSync(__dirname + '/../ios/watch.js','utf8'),{window,document,URL,location});
    watch('dock',id);assert.ok(paused && style);
    watch('restore',id);assert.equal(style,null);
}

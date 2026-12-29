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

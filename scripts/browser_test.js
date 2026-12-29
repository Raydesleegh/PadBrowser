// Local DOM and XHR fixtures; no browser installation or remote service needed.
'use strict';
const assert = require('node:assert/strict');
const vm = require('node:vm');
const load = name => require('node:fs').readFileSync(__dirname + '/../' + name, 'utf8');

{
    let walks = 0, checks = 0, changed;
    const parentElement = {tagName:'P', getClientRects() {checks++;return [1];}};
    const nodes = ['unrelated', 'one two one'].map(nodeValue => ({nodeValue, parentElement, length:nodeValue.length}));
    const document = {body:{},createTreeWalker() {
        walks++; let i=0; return {nextNode:() => nodes[i++]};
    },createRange:() => ({setStart(){},setEnd(){},getBoundingClientRect:() => ({top:0})})};
    class MutationObserver {constructor(cb) {changed=cb;} observe() {} disconnect() {}}
    const window = {getSelection:() => ({removeAllRanges(){},addRange(){}}),scrollBy(){}};
    const find = vm.runInNewContext(load('ios/find.js'),{document,window,MutationObserver,NodeFilter:{SHOW_TEXT:4}});
    assert.equal(find('ONE',0),'第 1 / 2 项');
    assert.equal(find('one',1),'第 2 / 2 项');
    assert.equal(find('one',-1),'第 1 / 2 项');
    assert.equal(walks,1); assert.equal(checks,1);
    nodes.pop(); changed();
    assert.equal(find('one',1),'没有匹配项'); assert.equal(walks,2);
}
{
    const pending=[],timers=[],received=[];
    class XMLHttpRequest {
        open(method,url) {assert.equal(method,'POST');this.op=new URL(url).pathname.split('/').pop();}
        setRequestHeader() {} send() {pending.push(this);}
    }
    function reply(op, value) {
        const xhr=pending.shift(); assert.equal(xhr.op,op);
        xhr.responseText=JSON.stringify(value);xhr.status=200;xhr.onload();
    }
    const window={},location=new URL('https://example.invalid/');
    const document={hidden:false,createDocumentFragment:()=>({dispatchEvent(){},addEventListener(){},removeEventListener(){}})};
    vm.runInNewContext(load('engine/socket.js'),{window,location,document,URL,XMLHttpRequest,TextDecoder,Event,MessageEvent,Blob,atob,
        setTimeout(fn,ms){timers.push({fn,ms});}});
    const socket = new window.WebSocket('wss://example.invalid/live');
    socket.onmessage=e=>received.push(e.data);
    reply('open',{id:'test'});assert.equal(pending.length,1);
    reply('poll',['hello','world'].map(text=>({kind:1,data:btoa(text)})));
    assert.deepEqual(received,['hello','world']);
    timers.shift().fn();document.hidden=true;reply('poll',null);
    assert.equal(timers.shift().ms,1000);
}
console.log('Find cache and socket batches passed');

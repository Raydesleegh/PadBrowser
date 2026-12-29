// Exercise the legacy WebKit media sink with synthetic data only.
'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const source = fs.readFileSync(__dirname + '/../engine/webmedia.js','utf8');
const watch = fs.readFileSync(__dirname + '/../ios/watch.js','utf8');
const id='abcdefghI_0';
const location = new URL('https://m.youtube.com/watch?v='+id);
const delay = ms=>new Promise(done=>setTimeout(done,ms));
class Video extends EventTarget {
    get src(){ return this.original; }
    set src(value){ this.original=value; }
    setAttribute(name,value){ this[name]=value; }
}
class WebURL extends URL {}
const v=new Video(), requests=[];
const response={videoDetails:{videoId:id},playabilityStatus:{status:'OK'},streamingData:{adaptiveFormats:[
    {height:720,mimeType:'video/mp4; codecs="avc1.640028"'},
    {height:1080,mimeType:'video/webm; codecs="vp9"'},
    {mimeType:'audio/mp4; codecs="mp4a.40.2"'}]}};
const p={getPlayerResponse(){return response;},setPlaybackQualityRange(lo,hi){assert.equal(lo,'hd720');assert.equal(hi,lo);},playVideo(){},pauseVideo(){}};
const document={createDocumentFragment(){return new EventTarget();},getElementById(){return p;},querySelector(){return v;}};
class XHR {
    open(method,url){assert.equal(method,'POST');assert.equal(url,location.origin+'/.padbrowser/socket/media');this.headers={};}
    setRequestHeader(k,val){this.headers[k]=val;}
    send(data){
        assert.equal(this.headers['X-Pad-Media'],'test-session');
        const track=this.headers['X-Pad-Track'];
        if(track==='end')return;
        assert.ok(data.byteLength<=512*1024);
        requests.push({track,data:new Uint8Array(data)});
        this.status=200;this.responseText=JSON.stringify({start:0,end:25});
        setTimeout(()=>this.onloadend(),1);
    }
}
const context={document,location,URL:WebURL,Event,setTimeout,clearTimeout,HTMLMediaElement:Video,XMLHttpRequest:XHR};
context.window=context;context.top=context;
async function run(){
    const wrong={...context,location:new URL('https://example.invalid/watch?v='+id)};
    wrong.window=wrong;wrong.top=wrong;
    vm.runInNewContext(source,wrong);assert.equal(wrong.MediaSource,undefined);
    vm.runInNewContext(source,context);const Media=context.MediaSource;
    vm.runInNewContext(source,context);assert.equal(context.MediaSource,Media);
    assert.ok(Media.isTypeSupported('video/mp4; codecs="avc1.640028"'));
    assert.ok(!Media.isTypeSupported('video/webm; codecs="vp9"'));
    const getLevels=()=>vm.runInNewContext(watch,context)('pageLevels',id);
    assert.equal(getLevels(),'720');
    response.videoDetails.videoId='01234567890';assert.equal(getLevels(),'');
    assert.equal(context.__padMedia('start','test-session',720,0,false),'unavailable');
    response.videoDetails.videoId=id;
    const media=new Media();v.src=WebURL.createObjectURL(media);
    assert.equal(media.readyState,'closed');
    assert.equal(context.__padMedia('start','test-session',720,0,false),'started');
    await delay(10);assert.equal(media.readyState,'open');
    const video=media.addSourceBuffer('video/mp4; codecs="avc1.640028"');
    const audio=media.addSourceBuffer('audio/mp4; codecs="mp4a.40.2"');
    const chunk=new Uint8Array(700000);chunk.fill(17);
    video.appendBuffer(chunk);chunk.fill(0);
    audio.appendBuffer(new Uint8Array([77,78]));
    await delay(100);
    assert.equal(requests.filter(x=>x.track==='video').reduce((n,r)=>n+r.data.length,0),700000);
    assert.ok(requests.filter(x=>x.track==='video').every(x=>x.data[0]===17));
    assert.equal(v.buffered.end(0),25);assert.equal(v.readyState,4);
    video.appendBuffer(new Uint8Array([42]));await delay(80);assert.equal(video.updating,true);
    assert.equal(context.__padMedia('clock','test-session',720,5,true),'ok');
    await delay(10);assert.equal(video.updating,false);assert.equal(v.currentTime,5);assert.equal(v.paused,true);
    context.__padMedia('stop');assert.equal(context.__padMedia('clock','test-session',720,8,false),'error');
    console.log('Legacy media bridge: quality, buffering, pause and teardown passed');
}
run().catch(err=>{console.error(err);process.exitCode=1;});

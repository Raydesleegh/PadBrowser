// Minimal clear fMP4 MediaSource sink for legacy iPad WebKit. The site's
// player remains responsible for choosing and fetching its own media. The
// system player consumes only complete fragments on the current device.
(function () {
    'use strict';
    if (window !== window.top || window.MediaSource || location.protocol !== 'https:' ||
        !/^(www|m)\.youtube\.com$/.test(location.host) || location.pathname !== '/watch') return;
    var id = new URL(location.href).searchParams.get('v');
    if (!id || !/^[A-Za-z0-9_-]{11}$/.test(id)) return;
    var active, next = 0, current, sources = Object.create(null);
    var endpoint = location.origin + '/.padbrowser/socket/media';
    var proto = HTMLMediaElement.prototype, originalSrc = Object.getOwnPropertyDescriptor(proto, 'src');
    if (!originalSrc || !originalSrc.configurable || !URL.createObjectURL || !URL.revokeObjectURL) return;

    function events(obj) {
        var bus = document.createDocumentFragment();
        obj.addEventListener = bus.addEventListener.bind(bus);
        obj.removeEventListener = bus.removeEventListener.bind(bus);
        obj.dispatchEvent = bus.dispatchEvent.bind(bus);
    }
    function fire(obj, type) {
        var e = new Event(type);
        obj.dispatchEvent(e);
    }
    function ranges(start, end) {
        return {length:end > start ? 1 : 0, start:function () {return start;}, end:function () {return end;}};
    }
    function typeOf(mime) {
        if (/^video\/mp4\s*;\s*codecs\s*=\s*"?avc1[.0-9a-f]*"?$/i.test(mime)) return 'video';
        if (/^audio\/mp4\s*;\s*codecs\s*=\s*"?mp4a\.40\.2"?$/i.test(mime)) return 'audio';
        return '';
    }
    function Source() {
        events(this);
        this.sourceBuffers = []; events(this.sourceBuffers);
        this.activeSourceBuffers = this.sourceBuffers;
        this.readyState = 'closed'; this.duration = NaN;
    }
    Source.isTypeSupported = function (type) {return !!typeOf(type);};
    Source.prototype.addSourceBuffer = function (type) {
        if (!typeOf(type)) throw new Error('Unsupported media type');
        var b = new Buffer(this, type); this.sourceBuffers.push(b); return b;
    };
    Source.prototype.removeSourceBuffer = function (b) {
        var i = this.sourceBuffers.indexOf(b);
        if (i >= 0) this.sourceBuffers.splice(i, 1);
    };
    Source.prototype.endOfStream = function () {
        this.readyState='ended';fire(this,'sourceended');
        var src=this,job=active;
        function drain(){
            if(!job||job.failed||active!==job||src!==current)return;
            src.sourceBuffers.forEach(flush);
            if(src.sourceBuffers.some(function(b){return b.length||b.sending;})){setTimeout(drain,150);return;}
            var end=new XMLHttpRequest();
            end.open('POST',endpoint,true);
            end.setRequestHeader('X-Pad-Media',job.key);
            end.setRequestHeader('X-Pad-Track','end');end.send(null);
        }
        drain();
    };
    function Buffer(source, type) {
        events(this); this.source = source; this.kind = typeOf(type);
        this.mode = 'segments'; this.timestampOffset = 0; this.appendWindowStart = 0; this.appendWindowEnd = Infinity;
        this.updating = false; this.buffered = ranges(0,0); this.chunks = []; this.length = 0;
    }
    Buffer.prototype.changeType = function (type) {
        if (typeOf(type) !== this.kind) throw new Error('Unsupported media type');
    };
    Buffer.prototype.abort = function () {
        this.chunks = []; this.length = 0;this.blocked=false;clearTimeout(this.timer);
        if (this.updating) {this.updating = false;fire(this,'abort');fire(this,'updateend');}
    };
    Buffer.prototype.remove = function (start, end) {
        if (end >= this.buffered.end(0)) this.buffered = ranges(0,0);
        else if (start <= this.buffered.start(0)) this.buffered = ranges(end,this.buffered.end(0));
        complete(this);
    };
    function complete(b) {
        b.updating = true;
        setTimeout(function () {
            if (!b.updating) return;
            b.updating = false; fire(b,'update');fire(b,'updateend');
        },0);
    }
    function flush(b) {
        clearTimeout(b.timer);
        var job = active;
        if (!job || job.failed || b.source !== current || !b.length || b.sending) return;
        var data = new Uint8Array(Math.min(b.length,512*1024)), offset = 0;
        while (offset < data.length) {
            var chunk=b.chunks[0], count=Math.min(chunk.length,data.length-offset);
            data.set(chunk.subarray(0,count), offset);
            offset+=count;
            if (count===chunk.length) b.chunks.shift();
            else b.chunks[0]=chunk.subarray(count);
        }
        b.length-=offset;b.sending=true;
        var xhr = new XMLHttpRequest();
        xhr.open('POST',endpoint,true);
        xhr.setRequestHeader('Content-Type','application/octet-stream');
        xhr.setRequestHeader('X-Pad-Media',job.key);
        xhr.setRequestHeader('X-Pad-Track',b.kind);
        xhr.timeout=12000;
        xhr.onloadend=function () {
            b.sending=false;
            if (active!==job || b.source!==current) return;
            if (xhr.status !== 200) {job.failed = true;fire(b,'error');return;}
            var result;
            try {result=JSON.parse(xhr.responseText);} catch (_) {job.failed=true;return;}
            if (result.end > result.start) {
                b.buffered=ranges(result.start,result.end);
                notify(b.source);
            }
            if (b.length) flush(b);
            if (b.blocked && b.buffered.end(0) <= job.time+22) {b.blocked=false;complete(b);}
        };
        xhr.send(data.buffer);
    }
    Buffer.prototype.appendBuffer = function (data) {
        if (this.length+data.byteLength>6*1024*1024) throw new Error('Media queue full');
        var v=ArrayBuffer.isView(data)?new Uint8Array(data.buffer,data.byteOffset,data.byteLength):new Uint8Array(data);
        // SourceBuffer callers may reuse the backing store after appendBuffer.
        this.chunks.push(v.slice()); this.length+=v.length;
        if (this.length>=256*1024) flush(this);
        else if (this.chunks.length===1) {var b=this;this.timer=setTimeout(function(){flush(b);},50);}
        if (this.length>=512*1024 || (active && this.buffered.end(0)>active.time+22)) {this.updating=true;this.blocked=true;}
        else complete(this);
    };
    function notify(src) {
        var v=src.video;
        if (!active || !v || src!==current) return;
        var low=0,high=Infinity;
        if (src.sourceBuffers.length<2) return;
        src.sourceBuffers.forEach(function(b) {low=Math.max(low,b.buffered.start(0));high=Math.min(high,b.buffered.end(0));});
        if (!(high>low)) return;
        src.ranges=ranges(low,high);
        if(!src.ready) {
            src.ready=true;
            ['loadedmetadata','loadeddata','canplay','playing'].forEach(function(e){fire(v,e);});
        }
        fire(v,'progress');
    }
    function open(src) {
        if (!src || src.readyState!=='closed' || !active) return;
        src.readyState='open';
        setTimeout(function () {if (active && current===src) {fire(src.video,'loadstart');fire(src,'sourceopen');}},0);
    }
    // The bridge lives for one manual selection. Undo both prototype and
    // element overrides on failure/stop so a later snapshot sees WebKit's src.
    var undo=[];
    function override(obj,name,descriptor) {
        var before=Object.getOwnPropertyDescriptor(obj,name);
        descriptor.configurable=true;
        Object.defineProperty(obj,name,descriptor);
        undo.push(function(){
            var now=Object.getOwnPropertyDescriptor(obj,name);
            if(!now || now.get!==descriptor.get || now.value!==descriptor.value)return;
            if(before)Object.defineProperty(obj,name,before);
            else delete obj[name];
        });
    }
    function replace(obj,name,value) {override(obj,name,{value:value,writable:true});}
    var create=URL.createObjectURL.bind(URL),revoke=URL.revokeObjectURL.bind(URL);
    replace(URL,'createObjectURL',function (obj) {
        if (!(obj instanceof Source)) return create(obj);
        var key='blob:'+location.origin+'/pad-video-'+(++next);
        sources[key]=obj;return key;
    });
    replace(URL,'revokeObjectURL',function (key) {if(sources[key])delete sources[key];else revoke(key);});
    function attach(v,key) {
        var src=sources[key];
        if (!src) return false;
        if (current && current!==src) {
            current.sourceBuffers.forEach(function(b){b.abort();});
            delete sources[current.url];
        }
        current=src;src.video=v;src.ranges=ranges(0,0);src.url=key;
        if (!v.__padSink) {
            replace(v,'__padSink',true);
            var muted=v.muted;
            undo.push(function(){v.muted=muted;});
            v.muted=true;
            var fields={currentSrc:function(){return current.url;}, buffered:function(){return current.ranges;},
                seekable:function(){return ranges(0,current.duration||0);},duration:function(){return current.duration;},
                readyState:function(){return current.ready?4:0;},networkState:function(){return 2;},
                paused:function(){return !active||active.paused;},ended:function(){return false;},
                videoWidth:function(){return active&&current.ready?Math.round(active.height*16/9):0;},
                videoHeight:function(){return active&&current.ready?active.height:0;}};
            Object.keys(fields).forEach(function(field){override(v,field,{get:fields[field]});});
            override(v,'currentTime',{get:function(){return active?active.time:0;},
                set:function(time){if(active&&Math.abs(time-active.time)>1)fire(v,'seeking');}});
            replace(v,'play',function(){if(active)fire(v,'play');return Promise.resolve();});
            replace(v,'pause',function(){});replace(v,'load',function(){});
        }
        open(src);return true;
    }
    override(proto,'src',{get:function(){return current&&current.video===this?current.url:originalSrc.get.call(this);},
        set:function(url){if(!attach(this,url))originalSrc.set.call(this,url);}});
    var setAttr=proto.setAttribute;
    replace(proto,'setAttribute',function(name,value){if(name!=='src'||!attach(this,value))setAttr.call(this,name,value);});
    replace(window,'MediaSource',Source);
    replace(window,'SourceBuffer',Buffer);
    replace(window,'__padMedia',function(op,key,height,time,paused){
        var p=document.getElementById('movie_player');
        if(op==='stop'){
            active=null;
            try {
                if(current)current.sourceBuffers.forEach(function(b){b.abort();});
                if(p&&p.pauseVideo)p.pauseVideo();
            } finally {
                while(undo.length)undo.pop()();
            }
            return 'stopped';
        }
        if(op==='clock'){
            if(!active||active.key!==key||active.failed)return 'error';
            active.time=time;active.paused=paused;
            if(current&&current.video){
                current.sourceBuffers.forEach(function(b){
                    if(b.blocked&&!b.sending&&b.buffered.end(0)<=time+22){b.blocked=false;complete(b);}
                });
                fire(current.video,'timeupdate');
            }
            return 'ok';
        }
        if(!p||!p.getPlayerResponse||!p.setPlaybackQualityRange)return 'unavailable';
        var response=p.getPlayerResponse();
        if(!response||!response.videoDetails||response.videoDetails.videoId!==id||response.playabilityStatus.status!=='OK')return 'unavailable';
        var label={144:'tiny',240:'small',360:'medium',480:'large',720:'hd720',1080:'hd1080'}[height];
        if(!label)return 'unsupported';
        if (current) current.sourceBuffers.forEach(function(b){b.abort();});
        active={key:key,height:height,time:time,paused:false};
        p.setPlaybackQualityRange(label,label);
        if((!current||current.readyState!=='closed')&&p.loadVideoById)p.loadVideoById(id,time,label);
        open(current);
        p.playVideo();
        if(time>0.5&&p.seekTo)p.seekTo(time,true);
        return 'started';
    });
})();

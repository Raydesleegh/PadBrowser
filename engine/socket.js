(function () {
    'use strict';
    function Socket(url, protocols) {
        var u = new URL(url, location.href), self = this, id, queue = [], sending = false;
        if (u.host !== location.host || u.protocol !== 'ws' + location.protocol.slice(4) || u.hash)
            throw new DOMException('Same-origin sockets only', 'SecurityError');
        var events = document.createDocumentFragment();
        this.addEventListener = events.addEventListener.bind(events);
        this.removeEventListener = events.removeEventListener.bind(events);
        this.dispatchEvent = events.dispatchEvent.bind(events);
        this.url = u.href; this.readyState = 0; this.protocol = ''; this.extensions = '';
        this.binaryType = 'blob'; this.bufferedAmount = 0;
        function emit(e) {
            events.dispatchEvent(e);
            if (typeof self['on' + e.type] === 'function') self['on' + e.type](e);
        }
        function finish(failed) {
            if (self.readyState === 3) return;
            self.readyState = 3;
            if (failed) emit(new Event('error'));
            emit(new CloseEvent('close', {code: failed ? 1006 : 1000, wasClean: !failed}));
        }
        function call(op, data, binary, done) {
            var x = new XMLHttpRequest();
            x.open('POST', location.origin + '/.padbrowser/socket/' + op + '?id=' + (id || '') + '&binary=' + (binary ? 1 : 0));
            x.setRequestHeader('X-Pad-Socket', '1'); x.timeout = 18000;
            x.onerror = x.ontimeout = function () {finish(true);};
            x.onload = function () {
                if (op === 'poll' && self.readyState !== 1) return;
                if (x.status !== 200) return finish(true);
                var reply;
                try {reply = JSON.parse(x.responseText);} catch (e) {return finish(true);}
                done(reply);
            };
            x.send(data);
        }
        function poll() {
            if (self.readyState !== 1) return;
            call('poll', null, false, function (batch) {
                if (self.readyState !== 1) return;
                setTimeout(poll, document.hidden ? 1000 : 0);
                if (batch) batch.forEach(receive);
            });
        }
        function receive(msg) {
            if (self.readyState !== 1) return;
            var raw = atob(msg.data || ''), bytes = new Uint8Array(raw.length);
            for (var i=0;i<raw.length;i++) bytes[i] = raw.charCodeAt(i);
            var data = msg.kind === 1 ? new TextDecoder().decode(bytes) : (self.binaryType === 'arraybuffer' ? bytes.buffer : new Blob([bytes]));
            emit(new MessageEvent('message', {data:data, origin:location.origin}));
        }
        function flush() {
            if (sending || !queue.length || self.readyState !== 1) return;
            sending = true;
            var entry = queue.shift();
            call('send',entry[0],typeof entry[0] !== 'string',function () {
                self.bufferedAmount -= entry[1]; sending = false; flush();
            });
        }
        this.send = function (data) {
            if (self.readyState !== 1) throw new DOMException('Not connected','InvalidStateError');
            var n = new Blob([data]).size;
            if (n > 1048576 || n+self.bufferedAmount > 4194304) throw new RangeError('Socket buffer full');
            self.bufferedAmount += n; queue.push([data,n]); flush();
        };
        this.close = function () {
            if (self.readyState >= 2) return;
            self.readyState = 2;
            if (id) call('close',null,false,function () {finish(false);});
        };
        call('open',JSON.stringify({url:u.href,protocols:typeof protocols === 'string' ? [protocols] : protocols || []}),false,function (r) {
            id = r.id; self.protocol = r.protocol;
            if (self.readyState !== 0) return call('close',null,false,function () {finish(false);});
            self.readyState = 1; poll(); emit(new Event('open'));
        });
    }
    ['CONNECTING','OPEN','CLOSING','CLOSED'].forEach(function (name,n) {Socket[name] = Socket.prototype[name] = n;});
    window.WebSocket = Socket;
})();

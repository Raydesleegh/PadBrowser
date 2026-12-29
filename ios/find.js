(function (term, direction) {
    if (!term || !document.body) return '没有匹配项';
    var text = term.toLowerCase(), state = window.__padFind;
    if (!state || state.term !== text || state.body !== document.body || !direction || state.dirty) {
        if (state) state.observer.disconnect();
        state = window.__padFind = {term:text, body:document.body, hits:[], index:0};
        var walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT), node;
        while (state.hits.length < 1500 && (node = walker.nextNode())) {
            if (!node.parentElement || /^(SCRIPT|STYLE|NOSCRIPT|TEXTAREA)$/.test(node.parentElement.tagName)) continue;
            var lower = node.nodeValue.toLowerCase(), i = lower.indexOf(text);
            // Test text first, so nonmatches never trigger layout queries.
            if (i < 0 || !node.parentElement.getClientRects().length) continue;
            while (i !== -1 && state.hits.length < 1500) {
                state.hits.push([node, i]); i = lower.indexOf(text, i + text.length);
            }
        }
        state.observer = new MutationObserver(function () {
            state.dirty = true; state.hits.length = 0; state.observer.disconnect();
        });
        state.observer.observe(document.body, {subtree:true, childList:true, characterData:true,
            attributes:true, attributeFilter:['class','style','hidden']});
    } else if (state.hits.length) {
        state.index = (state.index + direction + state.hits.length) % state.hits.length;
    }
    if (!state.hits.length) return '没有匹配项';
    var range = document.createRange(), match = state.hits[state.index];
    range.setStart(match[0], Math.min(match[0].length, match[1]));
    range.setEnd(match[0], Math.min(match[0].length, match[1] + text.length));
    var sel = window.getSelection(); sel.removeAllRanges(); sel.addRange(range);
    window.scrollBy(0, range.getBoundingClientRect().top - window.innerHeight * 0.4);
    return '第 ' + (state.index + 1) + ' / ' + state.hits.length + ' 项';
})

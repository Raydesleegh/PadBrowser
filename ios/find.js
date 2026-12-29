(function (term, direction) {
    var text = term.toLowerCase(), hits = [], node;
    var walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
    while ((node = walker.nextNode()) && hits.length < 1500) {
        if (!node.parentElement || /^(SCRIPT|STYLE|NOSCRIPT|TEXTAREA)$/.test(node.parentElement.tagName)
            || !node.parentElement.getClientRects().length) continue;
        var lower = node.nodeValue.toLowerCase(), i = 0;
        while ((i = lower.indexOf(text, i)) !== -1 && hits.length < 1500) {
            hits.push([node, i]); i += text.length;
        }
    }
    if (!hits.length) return '没有匹配项';
    var n = direction ? ((window.__padIndex || 0) + direction + hits.length) % hits.length : 0;
    window.__padIndex = n;
    var range = document.createRange(), match = hits[n];
    range.setStart(match[0], match[1]);
    range.setEnd(match[0], Math.min(match[0].length, match[1] + text.length));
    var sel = window.getSelection(); sel.removeAllRanges(); sel.addRange(range);
    var box = range.getBoundingClientRect();
    window.scrollBy(0, box.top - window.innerHeight * 0.4);
    return '第 ' + (n + 1) + ' / ' + hits.length + ' 项';
})

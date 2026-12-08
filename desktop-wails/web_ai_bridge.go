package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	maxWebAIActionTextRunes   = 24000
	maxWebAIImageDataURLBytes = 16 * 1024 * 1024
	maxWebAIRemoteImageBytes  = 12 * 1024 * 1024
	webAIImageFetchTimeout    = 8 * time.Second
)

// WebAITargetSession identifies another working Agent session shown in WebView2's
// native right-click "✦ 转发到其他会话" submenu.
type WebAITargetSession struct {
	AgentID   string `json:"agentId"`
	SessionID string `json:"sessionId"`
	Title     string `json:"title"`
}

// webAIPreloadScript is registered via WebView2 AddScriptToExecuteOnDocumentCreated
// for web-ai-* child windows only. It uses pure DOM creation + inline styles inside
// a closed ShadowRoot (zero innerHTML / outerHTML / <style> tags) so it works under
// Google Gemini & NotebookLM Trusted Types and strict CSP policies.
const webAIPreloadScript = `(function(){
  if (window !== window.top || window.__astrorderWebAIBridgeInstalled) return;
  window.__astrorderWebAIBridgeInstalled = true;

  var lastSelectionText = '';
  var pillHost = null;
  var pillBox = null;
  var pillStatus = null;
  var pillButtons = null;
  var hideTimer = null;
  var showTimer = null;

  function postAction(payload) {
    try {
      if (window.chrome && window.chrome.webview && typeof window.chrome.webview.postMessage === 'function') {
        window.chrome.webview.postMessage(JSON.stringify(payload));
      }
    } catch (e) {}
  }

  function isEditableNode(node) {
    var el = node && node.nodeType === 1 ? node : (node && node.parentElement);
    while (el) {
      var tag = (el.tagName || '').toUpperCase();
      if (tag === 'INPUT' || tag === 'TEXTAREA' || el.isContentEditable) return true;
      if (el.getAttribute && el.getAttribute('role') === 'textbox') return true;
      el = el.parentElement;
    }
    return false;
  }

  // Lightweight Trusted-Types-safe DOM -> Markdown serializer so selected code
  // blocks, inline code, tables, lists, headings, and links keep full fidelity.
  function detectCodeLang(node) {
    try {
      var codeEl = node.tagName === 'CODE' ? node : (node.querySelector && node.querySelector('code'));
      var cls = (codeEl && codeEl.className) || (node.className || '');
      if (typeof cls === 'string') {
        var m = cls.match(/(?:language-|lang-)([a-zA-Z0-9_+#.-]+)/);
        if (m && m[1]) return m[1];
      }
      var header = node.querySelector && node.querySelector('.code-block-decoration span, [class*="header"] span');
      var hText = header && header.textContent ? header.textContent.trim().toLowerCase() : '';
      if (hText && /^[a-z0-9_+#.-]{1,18}$/.test(hText) && hText !== 'copy' && hText !== 'code') {
        return hText;
      }
    } catch (e) {}
    return '';
  }

  // Detect visually hidden, CSS-hidden, screen-reader, and interactive chrome
  // elements on the LIVE DOM before cloning a Range so Gemini's hidden mobile
  // table headers (display:none) and .cdk-visually-hidden labels never leak.
  function isHiddenLiveElement(el) {
    if (!el || el.nodeType !== 1) return false;
    var tag = (el.tagName || '').toUpperCase();
    if (tag === 'SCRIPT' || tag === 'STYLE' || tag === 'NOSCRIPT' || tag === 'SVG' || tag === 'BUTTON' || tag === 'MAT-ICON') {
      return true;
    }
    if (el.hidden || el.getAttribute('aria-hidden') === 'true') return true;
    var cls = typeof el.className === 'string' ? el.className : '';
    if (cls && /(^|\s)(sr-only|visually-hidden|cdk-visually-hidden|screen-reader|mobile-header|table-row-header-mobile)(\s|$)/i.test(cls)) {
      return true;
    }
    try {
      var st = window.getComputedStyle(el);
      if (!st) return false;
      if (st.display === 'none' || st.visibility === 'hidden' || st.opacity === '0') return true;
      if (st.position === 'absolute' || st.position === 'fixed') {
        var w = parseFloat(st.width);
        var h = parseFloat(st.height);
        if ((w <= 1 && w >= 0) || (h <= 1 && h >= 0)) return true;
        if (st.clip === 'rect(0px, 0px, 0px, 0px)' || st.clipPath === 'inset(50%)') return true;
      }
    } catch (e) {}
    return false;
  }

  function isSkippedNode(node) {
    if (!node || node.nodeType !== 1) return false;
    if (node.getAttribute && node.getAttribute('data-astrorder-skip') === '1') return true;
    if (node.isConnected && isHiddenLiveElement(node)) return true;
    return false;
  }

  function serializeTable(tableEl) {
    var rows = tableEl.querySelectorAll('tr');
    if (!rows || rows.length === 0) return '';
    var lines = [];
    var headerEmitted = false;
    for (var r = 0; r < rows.length; r++) {
      if (isSkippedNode(rows[r])) continue;
      var cells = rows[r].querySelectorAll('th, td');
      var cols = [];
      for (var c = 0; c < cells.length; c++) {
        if (isSkippedNode(cells[c])) continue;
        var cellText = nodeToMarkdown(cells[c], 0)
          .replace(/\r?\n+/g, ' ')
          .replace(/\s+/g, ' ')
          .trim()
          .replace(/\|/g, '\\|');
        cols.push(cellText);
      }
      if (cols.length === 0) continue;
      // Guard against responsive mobile header labels duplicated at the start of body cells.
      var rowLabel = cols[0];
      if (headerEmitted && rowLabel && rowLabel.length >= 2) {
        for (var k = 1; k < cols.length; k++) {
          if (cols[k].indexOf(rowLabel) === 0 && cols[k].length > rowLabel.length) {
            var nextCh = cols[k].charAt(rowLabel.length);
            if (nextCh !== ' ' && nextCh !== ':' && nextCh !== '：') {
              cols[k] = cols[k].slice(rowLabel.length).trim();
            }
          }
        }
      }
      lines.push('| ' + cols.join(' | ') + ' |');
      if (!headerEmitted) {
        var sep = [];
        for (var s = 0; s < cols.length; s++) sep.push('---');
        lines.push('| ' + sep.join(' | ') + ' |');
        headerEmitted = true;
      }
    }
    return lines.length ? '\n' + lines.join('\n') + '\n\n' : '';
  }

  var BT = String.fromCharCode(96);
  var FENCE = BT + BT + BT;

  function nodeToMarkdown(node, listDepth) {
    if (!node) return '';
    if (node.nodeType === 3) return node.nodeValue || '';
    if (node.nodeType !== 1 && node.nodeType !== 11) return '';
    if (node.nodeType === 1 && isSkippedNode(node)) return '';
    var tag = node.nodeType === 1 ? (node.tagName || '').toUpperCase() : '';
    if (tag === 'SCRIPT' || tag === 'STYLE' || tag === 'NOSCRIPT' || tag === 'SVG' || tag === 'BUTTON' || tag === 'MAT-ICON') return '';
    if (tag === 'BR') return '\n';
    if (tag === 'HR') return '\n---\n\n';
    if (tag === 'TABLE') return serializeTable(node);
    if (tag === 'PRE' || tag === 'CODE-BLOCK') {
      var lang = detectCodeLang(node);
      var codeNode = node.querySelector && node.querySelector('code');
      var codeText = ((codeNode ? codeNode.textContent : node.textContent) || '').replace(/^\n+|\n+$/g, '');
      if (!codeText) return '';
      return '\n' + FENCE + lang + '\n' + codeText + '\n' + FENCE + '\n\n';
    }
    if (tag === 'CODE') {
      var inline = (node.textContent || '').replace(/\r?\n/g, ' ').trim();
      return inline ? BT + inline.split(BT).join('\\' + BT) + BT : '';
    }
    var childrenOut = '';
    var nextDepth = (tag === 'UL' || tag === 'OL') ? (listDepth + 1) : listDepth;
    var olIndex = 1;
    for (var i = 0; i < node.childNodes.length; i++) {
      var child = node.childNodes[i];
      if ((tag === 'UL' || tag === 'OL') && child.nodeType === 1 && (child.tagName || '').toUpperCase() === 'LI') {
        var indent = '';
        for (var d = 0; d < listDepth; d++) indent += '  ';
        var marker = tag === 'OL' ? (olIndex++ + '. ') : '- ';
        var liBody = nodeToMarkdown(child, nextDepth).trim().replace(/\n/g, '\n' + indent + '  ');
        if (liBody) childrenOut += indent + marker + liBody + '\n';
      } else {
        childrenOut += nodeToMarkdown(child, nextDepth);
      }
    }
    if (!tag) return childrenOut;
    if (/^H[1-6]$/.test(tag)) {
      var level = parseInt(tag.charAt(1), 10);
      var hashes = '';
      for (var h = 0; h < level; h++) hashes += '#';
      return '\n' + hashes + ' ' + childrenOut.trim() + '\n\n';
    }
    if (tag === 'STRONG' || tag === 'B') {
      var st = childrenOut.trim();
      return st ? '**' + st + '**' : '';
    }
    if (tag === 'EM' || tag === 'I') {
      var em = childrenOut.trim();
      return em ? '*' + em + '*' : '';
    }
    if (tag === 'A') {
      var href = node.getAttribute && node.getAttribute('href');
      var label = childrenOut.trim();
      if (href && /^https?:\/\//i.test(href) && label && label !== href) {
        return '[' + label + '](' + href + ')';
      }
      return label || href || '';
    }
    if (tag === 'BLOCKQUOTE') {
      var bq = childrenOut.trim();
      return bq ? '\n> ' + bq.replace(/\n/g, '\n> ') + '\n\n' : '';
    }
    if (tag === 'UL' || tag === 'OL') {
      return '\n' + childrenOut + '\n';
    }
    if (tag === 'P' || tag === 'DIV' || tag === 'SECTION' || tag === 'ARTICLE') {
      var trimmed = childrenOut.replace(/^\n+|\n+$/g, '');
      return trimmed ? trimmed + '\n\n' : '';
    }
    return childrenOut;
  }

  function cleanMarkdown(text) {
    return (text || '').replace(/\r\n/g, '\n').replace(/\n{3,}/g, '\n\n').trim();
  }

  function extractSelectionMarkdown(sel) {
    try {
      var plain = (sel.toString() || '').trim();
      if (!plain) return '';
      if (sel.rangeCount === 0) return plain;
      var range = sel.getRangeAt(0);
      var ancestor = range.commonAncestorContainer;
      var ancestorEl = ancestor && ancestor.nodeType === 1 ? ancestor : (ancestor && ancestor.parentElement);
      // If selection lies entirely inside a single <pre>/<code> block, wrap it in a code fence.
      var preEl = ancestorEl && ancestorEl.closest ? ancestorEl.closest('pre, code-block') : null;
      if (preEl) {
        var preLang = detectCodeLang(preEl);
        if (plain.indexOf('\n') !== -1 || plain.length >= 24) {
          return FENCE + preLang + '\n' + plain + '\n' + FENCE;
        }
        return BT + plain.split(BT).join('\\' + BT) + BT;
      }
      var marked = [];
      if (ancestorEl && ancestorEl.querySelectorAll) {
        var candidates = ancestorEl.querySelectorAll('*');
        for (var i = 0; i < candidates.length; i++) {
          var cand = candidates[i];
          if (range.intersectsNode && !range.intersectsNode(cand)) continue;
          if (isHiddenLiveElement(cand)) {
            cand.setAttribute('data-astrorder-skip', '1');
            marked.push(cand);
          }
        }
      }
      var frag;
      try {
        frag = range.cloneContents();
      } finally {
        for (var m = 0; m < marked.length; m++) {
          marked[m].removeAttribute('data-astrorder-skip');
        }
      }
      var hasRich = marked.length > 0 || (frag.querySelector && frag.querySelector('pre, code-block, code, table, ul, ol, h1, h2, h3, h4, blockquote, a[href^="http"]'));
      if (!hasRich) return plain;
      var md = cleanMarkdown(nodeToMarkdown(frag, 0));
      return md || plain;
    } catch (e) {
      return (sel && sel.toString ? sel.toString() : '').trim();
    }
  }

  function getActiveSelectionInfo() {
    try {
      var sel = window.getSelection && window.getSelection();
      if (!sel || sel.rangeCount === 0 || sel.isCollapsed) return null;
      if (isEditableNode(sel.anchorNode) || isEditableNode(sel.focusNode)) return null;
      var text = extractSelectionMarkdown(sel);
      if (!text || text.length < 2) return null;
      var range = sel.getRangeAt(0);
      var rect = range.getBoundingClientRect();
      if ((!rect || (rect.width === 0 && rect.height === 0)) && range.getClientRects) {
        var rects = range.getClientRects();
        if (rects && rects.length > 0) rect = rects[rects.length - 1];
      }
      if (!rect || (rect.width === 0 && rect.height === 0)) return null;
      return { text: text, rect: rect };
    } catch (e) {
      return null;
    }
  }

  function makeBtn(label, accent, onClick) {
    var btn = document.createElement('button');
    btn.type = 'button';
    btn.textContent = label;
    Object.assign(btn.style, {
      appearance: 'none',
      border: 'none',
      outline: 'none',
      cursor: 'pointer',
      padding: '4px 9px',
      borderRadius: '7px',
      fontSize: '12px',
      fontWeight: '600',
      lineHeight: '1.35',
      letterSpacing: '0.01em',
      whiteSpace: 'nowrap',
      fontFamily: '-apple-system, BlinkMacSystemFont, "Segoe UI", "Microsoft YaHei", sans-serif',
      color: accent ? '#fff9f5' : '#f1efe8',
      background: accent ? '#d96b27' : 'rgba(255,255,255,0.09)',
      transition: 'background 120ms ease, transform 90ms ease',
    });
    btn.addEventListener('mouseenter', function() {
      btn.style.background = accent ? '#e77935' : 'rgba(255,255,255,0.18)';
    });
    btn.addEventListener('mouseleave', function() {
      btn.style.background = accent ? '#d96b27' : 'rgba(255,255,255,0.09)';
    });
    btn.addEventListener('mousedown', function(e) {
      e.preventDefault();
      e.stopPropagation();
    });
    btn.addEventListener('click', function(e) {
      e.preventDefault();
      e.stopPropagation();
      onClick();
    });
    return btn;
  }

  function ensurePill() {
    if (pillHost && pillHost.isConnected) return;
    var rootParent = document.documentElement || document.body;
    if (!rootParent) return;
    pillHost = document.createElement('div');
    pillHost.setAttribute('data-astrorder-selection-host', '1');
    Object.assign(pillHost.style, {
      position: 'fixed',
      left: '0px',
      top: '0px',
      width: '0px',
      height: '0px',
      zIndex: '2147483647',
      pointerEvents: 'none',
    });

    var container = pillHost;
    if (typeof pillHost.attachShadow === 'function') {
      try { container = pillHost.attachShadow({ mode: 'closed' }); } catch (e) {}
    }

    pillBox = document.createElement('div');
    Object.assign(pillBox.style, {
      position: 'fixed',
      display: 'none',
      alignItems: 'center',
      gap: '4px',
      padding: '4px 5px',
      borderRadius: '10px',
      background: 'rgba(26, 28, 34, 0.94)',
      border: '1px solid rgba(255, 255, 255, 0.14)',
      boxShadow: '0 8px 24px rgba(0, 0, 0, 0.28), 0 1px 3px rgba(0, 0, 0, 0.2)',
      backdropFilter: 'blur(10px)',
      pointerEvents: 'auto',
      userSelect: 'none',
      zIndex: '2147483647',
    });

    pillButtons = document.createElement('div');
    Object.assign(pillButtons.style, {
      display: 'flex',
      alignItems: 'center',
      gap: '4px',
    });

    pillStatus = document.createElement('span');
    Object.assign(pillStatus.style, {
      display: 'none',
      padding: '3px 8px',
      fontSize: '12px',
      fontWeight: '600',
      color: '#7ee2b8',
      whiteSpace: 'nowrap',
      fontFamily: '-apple-system, BlinkMacSystemFont, "Segoe UI", "Microsoft YaHei", sans-serif',
    });

    function trigger(action, doneLabel) {
      var info = getActiveSelectionInfo();
      var text = (info && info.text) || lastSelectionText;
      if (!text) { hidePill(); return; }
      postAction({ type: 'astrorder:webai-action', action: action, text: text.slice(0, 24000) });
      pillButtons.style.display = 'none';
      pillStatus.textContent = doneLabel;
      pillStatus.style.display = 'inline-block';
      if (hideTimer) clearTimeout(hideTimer);
      hideTimer = setTimeout(function() { hidePill(); }, 700);
    }

    pillButtons.appendChild(makeBtn('✦ 填入会话', true, function() { trigger('quote', '✓ 已填入当前会话'); }));
    pillButtons.appendChild(makeBtn('直接发送', false, function() { trigger('send', '✓ 已发送给 Agent'); }));
    pillButtons.appendChild(makeBtn('存黑板', false, function() { trigger('blackboard', '✓ 已存入黑板'); }));

    pillBox.appendChild(pillButtons);
    pillBox.appendChild(pillStatus);
    container.appendChild(pillBox);
    rootParent.appendChild(pillHost);
  }

  function hidePill() {
    if (showTimer) { clearTimeout(showTimer); showTimer = null; }
    if (hideTimer) { clearTimeout(hideTimer); hideTimer = null; }
    if (pillBox) {
      pillBox.style.display = 'none';
      if (pillButtons) pillButtons.style.display = 'flex';
      if (pillStatus) pillStatus.style.display = 'none';
    }
  }

  function showPillForSelection() {
    var info = getActiveSelectionInfo();
    if (!info) {
      hidePill();
      return;
    }
    lastSelectionText = info.text;
    ensurePill();
    if (!pillBox) return;
    pillButtons.style.display = 'flex';
    pillStatus.style.display = 'none';
    pillBox.style.display = 'flex';
    pillBox.style.visibility = 'hidden';

    var boxW = pillBox.offsetWidth || 226;
    var boxH = pillBox.offsetHeight || 34;
    var centerX = info.rect.left + info.rect.width / 2;
    var left = Math.max(10, Math.min(window.innerWidth - boxW - 10, Math.round(centerX - boxW / 2)));
    var top = Math.round(info.rect.top - boxH - 10);
    if (top < 10) {
      top = Math.min(window.innerHeight - boxH - 10, Math.round(info.rect.bottom + 10));
    }
    pillBox.style.left = left + 'px';
    pillBox.style.top = top + 'px';
    pillBox.style.visibility = 'visible';
  }

  function scheduleShow() {
    if (showTimer) clearTimeout(showTimer);
    showTimer = setTimeout(showPillForSelection, 110);
  }

  document.addEventListener('mouseup', function(e) {
    if (e && e.button !== 0) return;
    scheduleShow();
  }, true);

  document.addEventListener('keyup', function(e) {
    if (!e) return;
    if (e.key === 'Escape') { hidePill(); return; }
    if (e.shiftKey || e.key === 'ArrowLeft' || e.key === 'ArrowRight' || e.key === 'ArrowUp' || e.key === 'ArrowDown') {
      scheduleShow();
    }
  }, true);

  document.addEventListener('mousedown', function(e) {
    if (pillHost && e && e.target === pillHost) return;
    hidePill();
  }, true);

  document.addEventListener('contextmenu', function() {
    var info = getActiveSelectionInfo();
    if (info && info.text) lastSelectionText = info.text;
    hidePill();
  }, true);

  document.addEventListener('selectionchange', function() {
    var info = getActiveSelectionInfo();
    if (info && info.text) {
      lastSelectionText = info.text;
    } else if (!hideTimer) {
      hidePill();
    }
  }, true);

  window.addEventListener('scroll', hidePill, true);
  window.addEventListener('resize', hidePill);

  function extractLatestAssistantText() {
    var selectors = [
      '[data-message-author-role="assistant"] .markdown',
      '[data-message-author-role="assistant"]',
      'model-response .markdown',
      'model-response message-content',
      'message-content',
      '.response-content',
      '[data-testid*="assistant"]',
      '[data-testid*="response"]',
      'main article'
    ];
    for (var i = 0; i < selectors.length; i++) {
      var nodes = document.querySelectorAll(selectors[i]);
      for (var j = nodes.length - 1; j >= 0; j--) {
        var md = cleanMarkdown(nodeToMarkdown(nodes[j], 0));
        var fallback = (nodes[j].innerText || '').trim();
        var best = md.length >= Math.floor(fallback.length * 0.6) ? md : fallback;
        if (best && best.length > 4) return best;
      }
    }
    return '';
  }

  function captureImageViaCanvas(sourceUrl) {
    try {
      var imgs = document.querySelectorAll('img');
      for (var i = 0; i < imgs.length; i++) {
        var img = imgs[i];
        if ((img.currentSrc === sourceUrl || img.src === sourceUrl) && img.naturalWidth > 0 && img.naturalHeight > 0) {
          var canvas = document.createElement('canvas');
          canvas.width = img.naturalWidth;
          canvas.height = img.naturalHeight;
          var ctx = canvas.getContext('2d');
          if (!ctx) continue;
          ctx.drawImage(img, 0, 0);
          var dataUrl = canvas.toDataURL('image/png');
          if (dataUrl && dataUrl.indexOf('data:image/') === 0) return dataUrl;
        }
      }
    } catch (e) {}
    return '';
  }

  function captureImageAndPost(action, sourceUrl, targetAgentId, targetSessionId, targetTitle) {
    if (!sourceUrl) return;
    var extra = {
      targetAgentId: targetAgentId || '',
      targetSessionId: targetSessionId || '',
      targetTitle: targetTitle || ''
    };
    function sendImg(url, mime) {
      postAction({
        type: 'astrorder:webai-action',
        action: action,
        imageDataUrl: url,
        mimeType: mime || 'image/png',
        fileName: 'web-ai-image.png',
        targetAgentId: extra.targetAgentId,
        targetSessionId: extra.targetSessionId,
        targetTitle: extra.targetTitle
      });
    }
    function sendCorsFallback() {
      postAction({
        type: 'astrorder:webai-action',
        action: 'image_cors_fallback',
        sourceUrl: sourceUrl,
        text: action,
        targetAgentId: extra.targetAgentId,
        targetSessionId: extra.targetSessionId,
        targetTitle: extra.targetTitle
      });
    }
    if (sourceUrl.indexOf('data:image/') === 0) {
      sendImg(sourceUrl, 'image/png');
      return;
    }
    if (typeof fetch === 'function') {
      fetch(sourceUrl, { credentials: 'include' }).then(function(res) {
        if (!res.ok) throw new Error('fetch failed');
        return res.blob();
      }).then(function(blob) {
        if (!blob || !blob.type || blob.type.indexOf('image/') !== 0) throw new Error('not image');
        var reader = new FileReader();
        reader.onload = function() {
          var url = typeof reader.result === 'string' ? reader.result : '';
          if (url && url.indexOf('data:image/') === 0) {
            sendImg(url, blob.type);
          } else {
            sendCorsFallback();
          }
        };
        reader.onerror = sendCorsFallback;
        reader.readAsDataURL(blob);
      }).catch(function() {
        var fromCanvas = captureImageViaCanvas(sourceUrl);
        if (fromCanvas) sendImg(fromCanvas, 'image/png');
        else sendCorsFallback();
      });
      return;
    }
    var fromCanvas = captureImageViaCanvas(sourceUrl);
    if (fromCanvas) sendImg(fromCanvas, 'image/png');
    else sendCorsFallback();
  }

  window.__astrorderDispatchNativeAction = function(action, fallbackText, sourceUrl, targetAgentId, targetSessionId, targetTitle) {
    hidePill();
    if (action === 'clipboard') {
      postAction({ type: 'astrorder:webai-action', action: 'clipboard' });
      return;
    }
    if (action === 'image' || action === 'forward_image') {
      captureImageAndPost(action, sourceUrl || '', targetAgentId, targetSessionId, targetTitle);
      return;
    }
    if (action === 'extract_latest') {
      var latest = extractLatestAssistantText();
      if (latest) {
        postAction({ type: 'astrorder:webai-action', action: 'quote', text: latest.slice(0, 24000) });
      } else {
        postAction({ type: 'astrorder:webai-action', action: 'notice', text: '当前页面暂未识别到 AI 回复，可先划选一段文字再发送' });
      }
      return;
    }
    var info = getActiveSelectionInfo();
    var best = ((info && info.text) || lastSelectionText || fallbackText || '').trim();
    if (!best) return;
    postAction({
      type: 'astrorder:webai-action',
      action: action,
      text: best.slice(0, 24000),
      targetAgentId: targetAgentId || '',
      targetSessionId: targetSessionId || '',
      targetTitle: targetTitle || ''
    });
  };

  function findPromptComposer() {
    var selectors = [
      '#prompt-textarea',
      'rich-textarea .ql-editor[contenteditable="true"]',
      '.ql-editor[contenteditable="true"]',
      'div.ProseMirror[contenteditable="true"]',
      'textarea[placeholder]',
      'textarea:not([disabled]):not([readonly])',
      '[contenteditable="true"][role="textbox"]',
      '[contenteditable="true"]'
    ];
    for (var i = 0; i < selectors.length; i++) {
      var list = document.querySelectorAll(selectors[i]);
      for (var j = 0; j < list.length; j++) {
        var el = list[j];
        var rect = el.getBoundingClientRect ? el.getBoundingClientRect() : null;
        if (rect && rect.width > 40 && rect.height > 16) return el;
      }
    }
    return null;
  }

  function clickSubmitButton() {
    var selectors = [
      'button[data-testid="send-button"]',
      'button[aria-label*="发送"]',
      'button[aria-label*="Send"]',
      'button[aria-label*="Submit"]',
      'button.send-button',
      'button[type="submit"]'
    ];
    for (var i = 0; i < selectors.length; i++) {
      var btn = document.querySelector(selectors[i]);
      if (btn && !btn.disabled && btn.getAttribute('aria-disabled') !== 'true') {
        btn.click();
        return true;
      }
    }
    return false;
  }

  window.__astrorderInjectPrompt = function(promptText, autoSubmit) {
    var text = (promptText || '').trim();
    if (!text) return;
    var el = findPromptComposer();
    if (!el) {
      postAction({ type: 'astrorder:webai-action', action: 'ask_fallback', text: text });
      return;
    }
    try {
      el.focus();
      var tag = (el.tagName || '').toUpperCase();
      if (tag === 'TEXTAREA' || tag === 'INPUT') {
        var proto = tag === 'TEXTAREA' ? window.HTMLTextAreaElement.prototype : window.HTMLInputElement.prototype;
        var setter = Object.getOwnPropertyDescriptor(proto, 'value');
        var nextVal = el.value && el.value.trim() ? (el.value.replace(/\s+$/, '') + '\n\n' + text) : text;
        if (setter && setter.set) setter.set.call(el, nextVal);
        else el.value = nextVal;
        el.dispatchEvent(new Event('input', { bubbles: true }));
        el.dispatchEvent(new Event('change', { bubbles: true }));
      } else {
        var sel = window.getSelection && window.getSelection();
        if (sel) {
          var range = document.createRange();
          range.selectNodeContents(el);
          range.collapse(false);
          sel.removeAllRanges();
          sel.addRange(range);
        }
        var existing = (el.textContent || '').trim();
        var toInsert = existing ? ('\n\n' + text) : text;
        var inserted = false;
        try { inserted = document.execCommand('insertText', false, toInsert); } catch (e) {}
        if (!inserted) {
          el.appendChild(document.createTextNode(toInsert));
          el.dispatchEvent(new Event('input', { bubbles: true }));
        }
      }
      if (autoSubmit) {
        setTimeout(clickSubmitButton, 160);
      }
      postAction({ type: 'astrorder:webai-action', action: 'ask_done', text: autoSubmit ? 'sent' : 'filled' });
    } catch (e) {
      postAction({ type: 'astrorder:webai-action', action: 'ask_fallback', text: text });
    }
  };
})();`

type webAIInboundMessage struct {
	Type            string `json:"type"`
	Action          string `json:"action"`
	Text            string `json:"text,omitempty"`
	SourceURL       string `json:"sourceUrl,omitempty"`
	ImageDataURL    string `json:"imageDataUrl,omitempty"`
	MimeType        string `json:"mimeType,omitempty"`
	FileName        string `json:"fileName,omitempty"`
	TargetAgentID   string `json:"targetAgentId,omitempty"`
	TargetSessionID string `json:"targetSessionId,omitempty"`
	TargetTitle     string `json:"targetTitle,omitempty"`
	Loading         bool   `json:"loading,omitempty"`
	CanGoBack       bool   `json:"canGoBack,omitempty"`
	CanGoForward    bool   `json:"canGoForward,omitempty"`
}

type webAIFrontendActionEvent struct {
	Slot            string `json:"slot"`
	Action          string `json:"action"`
	Text            string `json:"text,omitempty"`
	ImageDataURL    string `json:"imageDataUrl,omitempty"`
	MimeType        string `json:"mimeType,omitempty"`
	FileName        string `json:"fileName,omitempty"`
	TargetAgentID   string `json:"targetAgentId,omitempty"`
	TargetSessionID string `json:"targetSessionId,omitempty"`
	TargetTitle     string `json:"targetTitle,omitempty"`
}

type webAIFrontendNavEvent struct {
	Slot         string `json:"slot"`
	Loading      bool   `json:"loading"`
	CanGoBack    bool   `json:"canGoBack"`
	CanGoForward bool   `json:"canGoForward"`
}

func truncateWebAIRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	var b strings.Builder
	count := 0
	for _, r := range s {
		if count >= maxRunes {
			break
		}
		b.WriteRune(r)
		count++
	}
	return b.String()
}

func parseWebAIInboundMessage(raw string) (webAIInboundMessage, bool) {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "{") || len(trimmed) > maxWebAIImageDataURLBytes+65536 {
		return webAIInboundMessage{}, false
	}
	var msg webAIInboundMessage
	if err := json.Unmarshal([]byte(trimmed), &msg); err != nil {
		return webAIInboundMessage{}, false
	}
	if msg.Type == "astrorder:webai-nav" {
		return msg, true
	}
	if msg.Type != "astrorder:webai-action" && msg.Type != "astrorder:webai-context" {
		return webAIInboundMessage{}, false
	}
	switch msg.Action {
	case "quote", "send", "blackboard", "forward", "image", "forward_image", "extract_latest", "clipboard", "image_cors_fallback", "notice", "ask_done", "ask_fallback":
	default:
		return webAIInboundMessage{}, false
	}
	msg.Text = truncateWebAIRunes(strings.TrimSpace(msg.Text), maxWebAIActionTextRunes)
	msg.SourceURL = strings.TrimSpace(msg.SourceURL)
	msg.TargetAgentID = strings.TrimSpace(msg.TargetAgentID)
	msg.TargetSessionID = strings.TrimSpace(msg.TargetSessionID)
	msg.TargetTitle = truncateWebAIRunes(strings.TrimSpace(msg.TargetTitle), 80)
	if msg.ImageDataURL != "" {
		if len(msg.ImageDataURL) > maxWebAIImageDataURLBytes ||
			!strings.HasPrefix(msg.ImageDataURL, "data:image/") ||
			!strings.Contains(msg.ImageDataURL, ";base64,") {
			return webAIInboundMessage{}, false
		}
	}
	return msg, true
}

func fetchWebAIImageAsDataURL(ctx context.Context, rawURL string) (dataURL string, mimeType string, fileName string, ok bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return "", "", "", false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", "", "", false
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0")
	client := &http.Client{
		Timeout: webAIImageFetchTimeout,
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) >= 5 || (r.URL.Scheme != "http" && r.URL.Scheme != "https") {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", "", "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", "", false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxWebAIRemoteImageBytes+1))
	if err != nil || len(body) == 0 || len(body) > maxWebAIRemoteImageBytes {
		return "", "", "", false
	}
	detected := http.DetectContentType(body)
	ct := strings.ToLower(strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0]))
	if strings.HasPrefix(detected, "image/") {
		mimeType = detected
	} else if strings.HasPrefix(ct, "image/") {
		mimeType = ct
	} else {
		return "", "", "", false
	}
	ext := ".png"
	switch mimeType {
	case "image/jpeg":
		ext = ".jpg"
	case "image/webp":
		ext = ".webp"
	case "image/gif":
		ext = ".gif"
	}
	base := path.Base(u.Path)
	if base == "" || base == "." || base == "/" || len(base) > 64 {
		fileName = fmt.Sprintf("web-ai-%d%s", time.Now().Unix(), ext)
	} else if !strings.Contains(base, ".") {
		fileName = base + ext
	} else {
		fileName = base
	}
	return "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(body), mimeType, fileName, true
}

func (p *WebAIViewPool) handleRawMessage(win application.Window, raw string) {
	if p == nil || win == nil || !strings.HasPrefix(win.Name(), "web-ai-") {
		return
	}
	slot := strings.TrimPrefix(win.Name(), "web-ai-")
	if _, err := validateWebAISlot(slot); err != nil {
		return
	}
	msg, ok := parseWebAIInboundMessage(raw)
	if !ok {
		return
	}

	if msg.Type == "astrorder:webai-nav" {
		p.deliverNavToMain(webAIFrontendNavEvent{
			Slot:         slot,
			Loading:      msg.Loading,
			CanGoBack:    msg.CanGoBack,
			CanGoForward: msg.CanGoForward,
		})
		return
	}

	if msg.Type == "astrorder:webai-context" {
		if msg.Action == "clipboard" {
			p.deliverClipboardToMain(slot)
			return
		}
		p.dispatchNativeContextAction(slot, msg)
		return
	}

	if msg.Action == "clipboard" {
		p.deliverClipboardToMain(slot)
		return
	}

	if msg.Action == "image_cors_fallback" {
		sourceURL := msg.SourceURL
		finalAction := msg.Text
		if finalAction != "forward_image" {
			finalAction = "image"
		}
		targetAgentID := msg.TargetAgentID
		targetSessionID := msg.TargetSessionID
		targetTitle := msg.TargetTitle
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), webAIImageFetchTimeout)
			defer cancel()
			if dataURL, mimeType, fileName, fetched := fetchWebAIImageAsDataURL(ctx, sourceURL); fetched {
				p.deliverActionToMain(webAIFrontendActionEvent{
					Slot:            slot,
					Action:          finalAction,
					ImageDataURL:    dataURL,
					MimeType:        mimeType,
					FileName:        fileName,
					TargetAgentID:   targetAgentID,
					TargetSessionID: targetSessionID,
					TargetTitle:     targetTitle,
				})
				return
			}
			p.deliverActionToMain(webAIFrontendActionEvent{
				Slot:   slot,
				Action: "notice",
				Text:   "该图片受站点鉴权/跨域限制，请先右键点「复制图片」，再在空白处右键点「✦ 贴板图文 → 当前会话」",
			})
		}()
		return
	}

	p.deliverActionToMain(webAIFrontendActionEvent{
		Slot:            slot,
		Action:          msg.Action,
		Text:            msg.Text,
		ImageDataURL:    msg.ImageDataURL,
		MimeType:        msg.MimeType,
		FileName:        msg.FileName,
		TargetAgentID:   msg.TargetAgentID,
		TargetSessionID: msg.TargetSessionID,
		TargetTitle:     msg.TargetTitle,
	})
}

func (p *WebAIViewPool) deliverClipboardToMain(slot string) {
	owner := uintptr(0)
	if p != nil && p.shell != nil && p.shell.window != nil {
		owner = uintptr(p.shell.window.NativeWindow())
	}
	clip, err := readOSClipboard(owner)
	if err != nil || clip.Kind == "empty" {
		p.deliverActionToMain(webAIFrontendActionEvent{
			Slot:   slot,
			Action: "notice",
			Text:   "剪贴板为空：请先复制回答文字或右键「复制图片」",
		})
		return
	}
	if clip.Kind == "image" && clip.ImageDataURL != "" {
		p.deliverActionToMain(webAIFrontendActionEvent{
			Slot:         slot,
			Action:       "image",
			ImageDataURL: clip.ImageDataURL,
			MimeType:     clip.MimeType,
			FileName:     clip.FileName,
		})
		return
	}
	if clip.Kind == "text" && strings.TrimSpace(clip.Text) != "" {
		p.deliverActionToMain(webAIFrontendActionEvent{
			Slot:   slot,
			Action: "quote",
			Text:   truncateWebAIRunes(strings.TrimSpace(clip.Text), maxWebAIActionTextRunes),
		})
	}
}

func (p *WebAIViewPool) dispatchNativeContextAction(slot string, msg webAIInboundMessage) {
	p.mu.Lock()
	inst := p.views[slot]
	p.mu.Unlock()
	if inst == nil || inst.window == nil {
		if msg.Text != "" && msg.Action != "image" && msg.Action != "forward_image" && msg.Action != "extract_latest" {
			p.deliverActionToMain(webAIFrontendActionEvent{
				Slot:            slot,
				Action:          msg.Action,
				Text:            msg.Text,
				TargetAgentID:   msg.TargetAgentID,
				TargetSessionID: msg.TargetSessionID,
				TargetTitle:     msg.TargetTitle,
			})
		}
		return
	}
	actionJSON, _ := json.Marshal(msg.Action)
	textJSON, _ := json.Marshal(msg.Text)
	sourceJSON, _ := json.Marshal(msg.SourceURL)
	agentJSON, _ := json.Marshal(msg.TargetAgentID)
	sessionJSON, _ := json.Marshal(msg.TargetSessionID)
	titleJSON, _ := json.Marshal(msg.TargetTitle)
	script := fmt.Sprintf(
		`(function(){
  var act=%s, fb=%s, src=%s, ta=%s, ts=%s, tt=%s;
  if (typeof window.__astrorderDispatchNativeAction === 'function') {
    window.__astrorderDispatchNativeAction(act, fb, src, ta, ts, tt);
    return;
  }
  if (fb && window.chrome && window.chrome.webview) {
    window.chrome.webview.postMessage(JSON.stringify({type:'astrorder:webai-action',action:act,text:fb,targetAgentId:ta,targetSessionId:ts,targetTitle:tt}));
  } else if ((act === 'image' || act === 'forward_image') && src && window.chrome && window.chrome.webview) {
    window.chrome.webview.postMessage(JSON.stringify({type:'astrorder:webai-action',action:'image_cors_fallback',sourceUrl:src,text:act,targetAgentId:ta,targetSessionId:ts,targetTitle:tt}));
  }
})();`,
		string(actionJSON),
		string(textJSON),
		string(sourceJSON),
		string(agentJSON),
		string(sessionJSON),
		string(titleJSON),
	)
	inst.window.ExecJS(script)
}

func (p *WebAIViewPool) targetHostWindow(slot string) *application.WebviewWindow {
	if p == nil || p.shell == nil {
		return nil
	}
	p.mu.Lock()
	var host *application.WebviewWindow
	if slot != "" && p.views != nil {
		if inst := p.views[slot]; inst != nil && inst.hostWindow != nil {
			host = inst.hostWindow
		}
	}
	if host == nil && p.activeSlot != "" && p.views != nil {
		if inst := p.views[p.activeSlot]; inst != nil && inst.hostWindow != nil {
			host = inst.hostWindow
		}
	}
	p.mu.Unlock()
	if host != nil {
		return host
	}
	return p.shell.window
}

func (p *WebAIViewPool) deliverActionToMain(ev webAIFrontendActionEvent) {
	target := p.targetHostWindow(ev.Slot)
	if target == nil {
		return
	}
	payloadJSON, err := json.Marshal(ev)
	if err != nil {
		return
	}
	script := fmt.Sprintf(
		`window.dispatchEvent(new CustomEvent('astrorder:webai-action', { detail: %s }));`,
		string(payloadJSON),
	)
	target.ExecJS(script)
}

func (p *WebAIViewPool) deliverNavToMain(ev webAIFrontendNavEvent) {
	target := p.targetHostWindow(ev.Slot)
	if target == nil {
		return
	}
	payloadJSON, err := json.Marshal(ev)
	if err != nil {
		return
	}
	script := fmt.Sprintf(
		`window.dispatchEvent(new CustomEvent('astrorder:webai-nav', { detail: %s }));`,
		string(payloadJSON),
	)
	target.ExecJS(script)
}

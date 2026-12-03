// gcp-local console — light vanilla JS for polling pages.
// Each page sets window.__page to a function that runs on DOMContentLoaded.

(function () {
  function getJSON(url) {
    return fetch(url, { headers: { accept: 'application/json' } }).then(function (r) {
      if (!r.ok) throw new Error(url + ' -> ' + r.status);
      return r.json();
    });
  }

  function postJSON(url, body) {
    return fetch(url, {
      method: 'POST',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify(body || {}),
    }).then(function (r) {
      if (!r.ok) return r.text().then(function (t) { throw new Error(t || r.statusText); });
      return r.json().catch(function () { return {}; });
    });
  }

  function el(tag, props, children) {
    var e = document.createElement(tag);
    if (props) for (var k in props) {
      if (k === 'class') e.className = props[k];
      else if (k === 'text') e.textContent = props[k];
      else if (k === 'html') e.innerHTML = props[k];
      else if (k.startsWith('on') && typeof props[k] === 'function') e.addEventListener(k.slice(2), props[k]);
      else e.setAttribute(k, props[k]);
    }
    if (children) for (var i = 0; i < children.length; i++) {
      var c = children[i];
      if (c == null) continue;
      e.appendChild(typeof c === 'string' ? document.createTextNode(c) : c);
    }
    return e;
  }

  var ESCAPE = { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' };

  function escapeHTML(text) {
    return String(text == null ? '' : text).replace(/[&<>"']/g, function (c) { return ESCAPE[c]; });
  }

  function listRow(name, meta, opts) {
    opts = opts || {};
    var full = opts.full != null ? String(opts.full) : String(name == null ? '' : name);
    var row = el('li', { class: 'list-row', title: full });
    if (opts.active) row.classList.add('active');
    var body = el('div', { class: 'list-row-body' });
    body.appendChild(el('div', { class: 'list-row-name', text: String(name == null ? '' : name) }));
    var metaText = meta == null ? '' : String(meta);
    if (metaText !== '') body.appendChild(el('div', { class: 'list-row-meta', text: metaText }));
    row.appendChild(body);
    if (opts.chevron) row.appendChild(el('span', { class: 'list-row-chevron material-symbols-outlined', text: 'chevron_right' }));
    return row;
  }

  function relativeTime(d) {
    var diffMs = d.getTime() - Date.now();
    var future = diffMs > 0;
    var abs = Math.abs(diffMs) / 1000;
    if (abs < 60) return 'just now';
    var value, unit;
    if (abs < 3600) { value = Math.round(abs / 60); unit = 'min'; }
    else if (abs < 86400) { value = Math.round(abs / 3600); unit = 'hr'; }
    else if (abs < 86400 * 30) { value = Math.round(abs / 86400); unit = value === 1 ? 'day' : 'days'; }
    else { value = Math.round(abs / 86400 / 30); unit = 'mo'; }
    return future ? 'in ' + value + ' ' + unit : value + ' ' + unit + ' ago';
  }

  function time(value, opts) {
    opts = opts || {};
    var d = value instanceof Date ? value : new Date(value);
    var span = el('span', {});
    if (isNaN(d.getTime())) {
      span.textContent = value == null ? '' : String(value);
      return span;
    }
    span.textContent = opts.relative ? relativeTime(d) : new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'medium' }).format(d);
    span.title = d.toISOString();
    return span;
  }

  function code(text) {
    return escapeHTML(text).replace(/([./])/g, '$1<wbr>');
  }

  function copyText(text) {
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(text).catch(function () {});
      return;
    }
    var ta = document.createElement('textarea');
    ta.value = text;
    ta.setAttribute('readonly', '');
    ta.style.position = 'fixed';
    ta.style.top = '-9999px';
    document.body.appendChild(ta);
    ta.select();
    try { document.execCommand('copy'); } catch (e) {}
    ta.remove();
  }

  function copyButton(text) {
    var full = String(text == null ? '' : text);
    var btn = el('button', { type: 'button', class: 'copy-btn', title: 'Copy ' + full });
    var icon = el('span', { class: 'material-symbols-outlined', text: 'content_copy' });
    var timer;
    btn.appendChild(icon);
    btn.appendChild(document.createTextNode('Copy'));
    btn.addEventListener('click', function () {
      copyText(full);
      icon.textContent = 'check';
      clearTimeout(timer);
      timer = setTimeout(function () { icon.textContent = 'content_copy'; }, 1200);
    });
    return btn;
  }

  function breadcrumb(parent, leaf) {
    var nav = el('nav', { class: 'breadcrumb', 'aria-label': 'Breadcrumb' });
    nav.appendChild(el('span', { class: 'breadcrumb-part', text: String(parent == null ? '' : parent) }));
    nav.appendChild(el('span', { class: 'breadcrumb-sep material-symbols-outlined', text: 'chevron_right' }));
    nav.appendChild(el('span', { class: 'breadcrumb-part current', text: String(leaf == null ? '' : leaf) }));
    return nav;
  }

  function confirmStep(button, opts) {
    opts = opts || {};
    var question = opts.question != null ? opts.question : 'Are you sure?';
    var confirmLabel = opts.confirmLabel || 'Confirm';
    var cancelLabel = opts.cancelLabel || 'Cancel';
    var onConfirm = typeof opts.onConfirm === 'function' ? opts.onConfirm : function () { return Promise.resolve(); };
    var onSuccess = typeof opts.onSuccess === 'function' ? opts.onSuccess : null;
    var onError = typeof opts.onError === 'function' ? opts.onError : null;

    button.addEventListener('click', function () {
      if (!button.parentNode) return;
      var qText = typeof question === 'function' ? question() : question;
      var confirmText = typeof confirmLabel === 'function' ? confirmLabel() : confirmLabel;
      var cancelText = typeof cancelLabel === 'function' ? cancelLabel() : cancelLabel;
      var step = el('span', { class: 'confirm-step' });
      var q = el('span', { class: 'confirm-question', text: qText });
      var confirmBtn = el('button', { class: 'btn-destructive', text: confirmText });
      var cancelBtn = el('button', { class: 'secondary', text: cancelText });

      function close() {
        if (step.parentNode) step.parentNode.removeChild(step);
        button.style.display = '';
      }

      cancelBtn.addEventListener('click', function () { close(); });

      confirmBtn.addEventListener('click', function () {
        confirmBtn.disabled = true;
        cancelBtn.disabled = true;
        Promise.resolve().then(onConfirm).then(function () {
          close();
          if (onSuccess) onSuccess();
        }).catch(function (err) {
          close();
          if (onError) onError(err);
        });
      });

      step.appendChild(q);
      step.appendChild(confirmBtn);
      step.appendChild(cancelBtn);
      button.style.display = 'none';
      button.parentNode.insertBefore(step, button.nextSibling);
    });
  }

  function poll(fn, ms) {
    var stopped = false;
    function tick() {
      if (stopped) return;
      // re-render would wipe an open confirm step
      var busy = document.querySelector('.confirm-step');
      var run = busy ? Promise.resolve() : Promise.resolve(fn()).catch(function () { /* swallow */ });
      run.then(function () {
        if (!stopped) setTimeout(tick, ms);
      });
    }
    tick();
    return function () { stopped = true; };
  }

  function wireCopyButton() {
    var btn = document.getElementById('copy-env');
    var lines = document.getElementById('connect-lines');
    if (!btn || !lines || !navigator.clipboard) return;
    btn.addEventListener('click', function () {
      navigator.clipboard.writeText(lines.textContent).then(function () {
        var original = btn.textContent;
        btn.textContent = 'Copied';
        setTimeout(function () { btn.textContent = original; }, 1200);
      }).catch(function () { /* clipboard blocked */ });
    });
  }

  function childTagFor(el) {
    var tag = el.tagName;
    if (tag === 'UL' || tag === 'OL') return 'li';
    if (tag === 'TBODY' || tag === 'TABLE') return 'tr';
    return 'div';
  }

  function tableColspan(el) {
    var table = el.tagName === 'TABLE' ? el : el.closest('table');
    if (!table) return 1;
    var headerRow = table.querySelector('thead tr');
    if (!headerRow) return 1;
    var cells = headerRow.querySelectorAll('th, td');
    return cells.length > 0 ? cells.length : 1;
  }

  // Build the block element for the container's tag. Tables wrap the block in
  // a <td> colspan-ed to the header row width. Returns { outer, inner }.
  function makeListStateBlock(el, state) {
    var tag = childTagFor(el);
    if (tag === 'tr') {
      var tr = document.createElement('tr');
      tr.className = 'list-state ' + state;
      tr.setAttribute('data-list-state', state);
      var td = document.createElement('td');
      td.setAttribute('colspan', String(tableColspan(el)));
      tr.appendChild(td);
      return { outer: tr, inner: td };
    }
    var block = document.createElement(tag);
    block.className = 'list-state ' + state;
    block.setAttribute('data-list-state', state);
    return { outer: block, inner: block };
  }

  function listSentence(text) {
    var p = document.createElement('p');
    p.className = 'list-state-sentence';
    p.appendChild(document.createTextNode(text == null ? '' : String(text)));
    return p;
  }

  // listEmpty hint: if hintHTML starts with "<code>" it is a command rendered
  // after the fixed lead-in "Create one with "; otherwise it is a full phrase
  // rendered verbatim. Callers escape < and > inside commands as &lt; &gt;.
  function listHint(hintHTML) {
    var p = document.createElement('p');
    p.className = 'list-state-hint';
    if (typeof hintHTML !== 'string' || hintHTML.length === 0) return p;
    if (hintHTML.indexOf('<code>') === 0) {
      p.appendChild(document.createTextNode('Create one with '));
      p.insertAdjacentHTML('beforeend', hintHTML);
    } else {
      p.innerHTML = hintHTML;
    }
    return p;
  }

  function listLoading(el) {
    if (!el) return;
    el.innerHTML = '';
    var block = makeListStateBlock(el, 'loading');
    block.inner.appendChild(listSentence('Loading…'));
    el.appendChild(block.outer);
  }

  function listEmpty(el, sentence, hintHTML) {
    if (!el) return;
    el.innerHTML = '';
    var block = makeListStateBlock(el, 'empty');
    block.inner.appendChild(listSentence(sentence));
    block.inner.appendChild(listHint(hintHTML));
    el.appendChild(block.outer);
  }

  function listError(el, url, message) {
    if (!el) return;
    el.innerHTML = '';
    var block = makeListStateBlock(el, 'error');
    var sentence = document.createElement('p');
    sentence.className = 'list-state-sentence';
    sentence.appendChild(document.createTextNode("Couldn't load "));
    var code = document.createElement('code');
    code.appendChild(document.createTextNode(url == null ? '' : String(url)));
    sentence.appendChild(code);
    block.inner.appendChild(sentence);
    var hint = document.createElement('p');
    hint.className = 'list-state-hint';
    hint.appendChild(document.createTextNode(message == null ? '' : String(message)));
    block.inner.appendChild(hint);
    el.appendChild(block.outer);
  }

  window.gcp = {
    getJSON: getJSON,
    postJSON: postJSON,
    el: el,
    poll: poll,
    listRow: listRow,
    time: time,
    code: code,
    copyButton: copyButton,
    breadcrumb: breadcrumb,
    confirmStep: confirmStep,
    listLoading: listLoading,
    listEmpty: listEmpty,
    listError: listError,
  };


  function bindPanels() {
    var sections = document.querySelectorAll('[data-panel]');
    for (var i = 0; i < sections.length; i++) {
      var section = sections[i];
      var title = section.querySelector('.panel-title');
      var body = section.querySelector('.panel-body');
      if (!title || !body) continue;
      var key = section.getAttribute('data-storage-key');
      function storedValue() {
        try {
          return key ? localStorage.getItem(key) : null;
        } catch (e) {
          return null;
        }
      }
      function setOpen(open) {
        body.hidden = !open;
        title.setAttribute('aria-expanded', open ? 'true' : 'false');
        var icon = title.querySelector('.panel-toggle');
        if (icon) icon.textContent = open ? 'expand_less' : 'expand_more';
      }
      setOpen(storedValue() === 'open');
      title.addEventListener('click', function () {
        var open = body.hidden;
        setOpen(open);
        try { if (key) localStorage.setItem(key, open ? 'open' : 'closed'); } catch (e) { /* storage unavailable */ }
      });
    }
  }

  document.addEventListener('DOMContentLoaded', bindPanels);

  document.addEventListener('DOMContentLoaded', function () {
    var tabs = document.querySelectorAll('.connect-tab');
    var examples = document.querySelectorAll('.connect-example');
    if (!tabs.length || !examples.length) return;
    function select(tab) {
      var key = tab.getAttribute('data-tab');
      for (var i = 0; i < tabs.length; i++) {
        tabs[i].setAttribute('aria-selected', tabs[i] === tab ? 'true' : 'false');
      }
      for (var j = 0; j < examples.length; j++) {
        examples[j].hidden = examples[j].getAttribute('data-example') !== key;
      }
    }
    for (var i = 0; i < tabs.length; i++) {
      tabs[i].addEventListener('click', function () { select(this); });
    }
  });

  document.addEventListener('DOMContentLoaded', function () {
    if (typeof window.__page === 'function') {
      try { window.__page(); } catch (e) { console.error(e); }
    }
    wireCopyButton();
  });
})();

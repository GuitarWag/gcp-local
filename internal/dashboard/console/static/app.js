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

  window.gcp = { getJSON: getJSON, postJSON: postJSON, el: el, poll: poll, confirmStep: confirmStep };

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
    if (typeof window.__page === 'function') {
      try { window.__page(); } catch (e) { console.error(e); }
    }
  });
})();

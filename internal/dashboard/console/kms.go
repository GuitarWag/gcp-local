package console

import (
	"encoding/json"
	"html/template"
	"net/http"
	"strings"
)

const apiVersions = "versions"

const kmsPageJS = `
window.__page = function () {
  var ringsEl = document.getElementById('rings');
  var keysEl = document.getElementById('keys');
  var cipherTitle = document.getElementById('cipher-title');
  var ctOut = document.getElementById('ciphertext-out');
  var ctBar = document.getElementById('cipher-bar');
  var ctCopy = document.getElementById('cipher-copy');
  var ptOut = document.getElementById('plaintext-out');
  var ptBar = document.getElementById('plain-bar');
  var ptCopy = document.getElementById('plain-copy');
  var encForm = document.getElementById('enc-form');
  var decForm = document.getElementById('dec-form');
  var versionsTable = document.getElementById('versions-table');
  var versionsCount = document.getElementById('versions-count');
  var versionsStaticHTML = versionsTable && versionsTable.tBodies && versionsTable.tBodies[0] ? versionsTable.tBodies[0].innerHTML : '';
  var state = { ring: '', key: '' };

  function versionsTbody() {
    if (!versionsTable) return null;
    return versionsTable.tBodies && versionsTable.tBodies[0];
  }
  function clearVersions() {
    var tbody = versionsTbody();
    if (tbody) tbody.innerHTML = versionsStaticHTML;
    if (versionsCount) versionsCount.textContent = '';
  }
  function hasItemRows(el) {
    if (!el) return false;
    for (var i = 0; i < el.children.length; i++) {
      if (!el.children[i].classList.contains('list-state')) return true;
    }
    return false;
  }

  function setActive(ul, key) {
    Array.prototype.forEach.call(ul.children, function (li) {
      li.classList.toggle('active', li.dataset.key === key);
    });
  }

  function showOut(pre, bar, copyWrap, value) {
    pre.innerHTML = '';
    var span = gcp.el('span', { class: 'code' });
    span.innerHTML = gcp.code(value);
    pre.appendChild(span);
    bar.hidden = false;
    copyWrap.innerHTML = '';
    copyWrap.appendChild(gcp.copyButton(value));
  }
  function showError(pre, bar, text) {
    bar.hidden = true;
    pre.textContent = text;
  }

  function loadRings() {
    var url = '/console/api/kms/keyrings';
    if (!hasItemRows(ringsEl)) gcp.listLoading(ringsEl);
    return gcp.getJSON(url).then(function (data) {
      var rows = data.keyRings || [];
      if (rows.length === 0) {
        gcp.listEmpty(ringsEl, 'No key rings yet.', '<code>gcloud kms keyrings create &lt;ring&gt; --location &lt;location&gt;</code>');
        return;
      }
      ringsEl.innerHTML = '';
      rows.forEach(function (k) {
        var meta = k.createTime ? gcp.time(k.createTime, { relative: true }).textContent : '';
        var row = gcp.listRow(k.id, meta, { full: k.name, active: state.ring === k.name, chevron: true });
        row.dataset.key = k.name;
        row.addEventListener('click', function () { state.ring = k.name; state.key = ''; setActive(ringsEl, k.name); clearVersions(); gcp.listLoading(keysEl); loadKeys(); cipherTitle.textContent = 'Encrypt / Decrypt'; hideOuts(); });
        ringsEl.appendChild(row);
      });
    }).catch(function (e) { gcp.listError(ringsEl, url, e.message); });
  }
  function loadKeys() {
    if (!state.ring) return;
    var url = '/console/api/kms/cryptokeys?keyring=' + encodeURIComponent(state.ring);
    if (!hasItemRows(keysEl)) gcp.listLoading(keysEl);
    return gcp.getJSON(url).then(function (data) {
      var rows = data.cryptoKeys || [];
      if (rows.length === 0) {
        gcp.listEmpty(keysEl, 'No keys yet.', '<code>gcloud kms keys create &lt;key&gt; --keyring &lt;ring&gt; --location &lt;location&gt; --purpose encryption</code>');
        return;
      }
      keysEl.innerHTML = '';
      rows.forEach(function (k) {
        var meta = k.createTime ? gcp.time(k.createTime, { relative: true }).textContent : '';
        var row = gcp.listRow(k.id, meta, { full: k.name, active: state.key === k.name, chevron: true });
        row.dataset.key = k.name;
        row.addEventListener('click', function () { state.key = k.name; setActive(keysEl, k.name); cipherTitle.textContent = 'Encrypt / Decrypt · ' + k.id; gcp.listLoading(versionsTbody()); loadVersions(); });
        keysEl.appendChild(row);
      });
    }).catch(function (e) { gcp.listError(keysEl, url, e.message); });
  }
  function loadVersions() {
    var tbody = versionsTbody();
    if (!state.key) { clearVersions(); return; }
    var url = '/console/api/kms/versions?key=' + encodeURIComponent(state.key);
    return gcp.getJSON(url).then(function (data) {
      var rows = (data && data.versions) || [];
      if (!tbody) return;
      if (versionsCount) versionsCount.textContent = rows.length + (rows.length === 1 ? ' version' : ' versions');
      if (rows.length === 0) {
        gcp.listEmpty(tbody, 'No versions yet.', '<code>gcloud kms keys versions create --key &lt;key&gt; --keyring &lt;ring&gt; --location &lt;location&gt;</code>');
        return;
      }
      tbody.innerHTML = '';
      rows.forEach(function (v) {
        var tr = gcp.el('tr');
        var numTd = gcp.el('td', { class: 'num', text: String(v.number) });
        tr.appendChild(numTd);
        tr.appendChild(gcp.el('td', { text: v.state || '' }));
        tr.appendChild(gcp.el('td', { text: v.algorithm || '' }));
        tr.appendChild(gcp.el('td', { text: v.protectionLevel || '' }));
        var createTd = gcp.el('td');
        createTd.appendChild(gcp.time(v.createTime || ''));
        tr.appendChild(createTd);
        var generateTd = gcp.el('td');
        generateTd.appendChild(gcp.time(v.generateTime || ''));
        tr.appendChild(generateTd);
        var destroyTd = gcp.el('td');
        if (v.destroyTime) destroyTd.appendChild(gcp.time(v.destroyTime));
        tr.appendChild(destroyTd);
        tbody.appendChild(tr);
      });
    }).catch(function (e) { if (tbody) gcp.listError(tbody, url, e.message); });
  }
  function hideOuts() {
    ctBar.hidden = true;
    ptBar.hidden = true;
    ctOut.textContent = 'ciphertext appears here';
    ptOut.textContent = 'plaintext appears here';
  }
  encForm.addEventListener('submit', function (ev) {
    ev.preventDefault();
    if (!state.key) { ctOut.textContent = 'select a key first'; return; }
    var fd = new FormData(encForm);
    gcp.postJSON('/console/api/kms/encrypt?key=' + encodeURIComponent(state.key), { plaintext: fd.get('plaintext') || '' }).then(function (r) {
      showOut(ctOut, ctBar, ctCopy, r.ciphertext || '');
    }).catch(function (e) { showError(ctOut, ctBar, 'error: ' + e.message); });
  });
  decForm.addEventListener('submit', function (ev) {
    ev.preventDefault();
    if (!state.key) { ptOut.textContent = 'select a key first'; return; }
    var fd = new FormData(decForm);
    gcp.postJSON('/console/api/kms/decrypt?key=' + encodeURIComponent(state.key), { ciphertext: fd.get('ciphertext') || '' }).then(function (r) {
      showOut(ptOut, ptBar, ptCopy, r.plaintext || '');
    }).catch(function (e) { showError(ptOut, ptBar, 'error: ' + e.message); });
  });
  loadRings();
  clearVersions();
};
`

func (s *Service) pageKMS(w http.ResponseWriter, _ *http.Request) {
	s.render(w, "kms.html", "Cloud KMS", "kms", map[string]any{
		"PageScript": template.JS(kmsPageJS),
	})
}

type kmsEncReq struct {
	Plaintext string `json:"plaintext"`
}
type kmsDecReq struct {
	Ciphertext string `json:"ciphertext"`
}

func (s *Service) apiKMS(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/console/api/kms/")
	switch rest {
	case "keyrings":
		rings, err := s.opts.KMS.ConsoleKeyRings()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"keyRings": rings})
	case "cryptokeys":
		ring := r.URL.Query().Get("keyring")
		if ring == "" {
			writeErr(w, http.StatusBadRequest, "keyring required")
			return
		}
		keys, err := s.opts.KMS.ConsoleCryptoKeys(ring)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"cryptoKeys": keys})
	case apiVersions:
		key := r.URL.Query().Get("key")
		if key == "" {
			writeErr(w, http.StatusBadRequest, "key required")
			return
		}
		rows, err := s.opts.KMS.ConsoleCryptoKeyVersions(key)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{apiVersions: rows})
	case "encrypt":
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, "POST required")
			return
		}
		key := r.URL.Query().Get("key")
		if key == "" {
			writeErr(w, http.StatusBadRequest, "key required")
			return
		}
		var req kmsEncReq
		_ = json.NewDecoder(r.Body).Decode(&req)
		ct, err := s.opts.KMS.ConsoleEncrypt(key, req.Plaintext)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ciphertext": ct})
	case "decrypt":
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, "POST required")
			return
		}
		key := r.URL.Query().Get("key")
		if key == "" {
			writeErr(w, http.StatusBadRequest, "key required")
			return
		}
		var req kmsDecReq
		_ = json.NewDecoder(r.Body).Decode(&req)
		pt, err := s.opts.KMS.ConsoleDecrypt(key, req.Ciphertext)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"plaintext": pt})
	default:
		http.NotFound(w, r)
	}
}

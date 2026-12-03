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
  var ptOut = document.getElementById('plaintext-out');
  var encForm = document.getElementById('enc-form');
  var decForm = document.getElementById('dec-form');
  var versionsTable = document.getElementById('versions-table');
  var versionsStaticHTML = versionsTable && versionsTable.tBodies && versionsTable.tBodies[0] ? versionsTable.tBodies[0].innerHTML : '';
  var state = { ring: '', key: '' };

  function versionsTbody() {
    if (!versionsTable) return null;
    return versionsTable.tBodies && versionsTable.tBodies[0];
  }
  function clearVersions() {
    var tbody = versionsTbody();
    if (tbody) tbody.innerHTML = versionsStaticHTML;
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
        var li = gcp.el('li', { 'data-key': k.name, text: k.id });
        li.style.cursor = 'pointer';
        li.addEventListener('click', function () { state.ring = k.name; state.key = ''; setActive(ringsEl, k.name); clearVersions(); gcp.listLoading(keysEl); loadKeys(); cipherTitle.textContent = 'Encrypt / Decrypt'; });
        ringsEl.appendChild(li);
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
        var li = gcp.el('li', { 'data-key': k.name, text: k.id });
        li.style.cursor = 'pointer';
        li.addEventListener('click', function () { state.key = k.name; setActive(keysEl, k.name); cipherTitle.textContent = 'Encrypt / Decrypt · ' + k.id; gcp.listLoading(versionsTbody()); loadVersions(); });
        keysEl.appendChild(li);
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
      if (rows.length === 0) {
        gcp.listEmpty(tbody, 'No versions yet.', '<code>gcloud kms keys versions create --key &lt;key&gt; --keyring &lt;ring&gt; --location &lt;location&gt;</code>');
        return;
      }
      tbody.innerHTML = '';
      rows.forEach(function (v) {
        var tr = gcp.el('tr');
        tr.appendChild(gcp.el('td', { text: String(v.number), class: 'num' }));
        tr.appendChild(gcp.el('td', { text: v.state || '' }));
        tr.appendChild(gcp.el('td', { text: v.algorithm || '' }));
        tr.appendChild(gcp.el('td', { text: v.protectionLevel || '' }));
        tr.appendChild(gcp.el('td', { text: v.createTime || '' }));
        tr.appendChild(gcp.el('td', { text: v.generateTime || '' }));
        tr.appendChild(gcp.el('td', { text: v.destroyTime || '' }));
        tbody.appendChild(tr);
      });
    }).catch(function (e) { if (tbody) gcp.listError(tbody, url, e.message); });
  }
  encForm.addEventListener('submit', function (ev) {
    ev.preventDefault();
    if (!state.key) { ctOut.textContent = 'select a key first'; return; }
    var fd = new FormData(encForm);
    gcp.postJSON('/console/api/kms/encrypt?key=' + encodeURIComponent(state.key), { plaintext: fd.get('plaintext') || '' }).then(function (r) {
      ctOut.textContent = r.ciphertext || '';
    }).catch(function (e) { ctOut.textContent = 'error: ' + e.message; });
  });
  decForm.addEventListener('submit', function (ev) {
    ev.preventDefault();
    if (!state.key) { ptOut.textContent = 'select a key first'; return; }
    var fd = new FormData(decForm);
    gcp.postJSON('/console/api/kms/decrypt?key=' + encodeURIComponent(state.key), { ciphertext: fd.get('ciphertext') || '' }).then(function (r) {
      ptOut.textContent = r.plaintext || '';
    }).catch(function (e) { ptOut.textContent = 'error: ' + e.message; });
  });
  loadRings();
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

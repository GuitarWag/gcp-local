package console

import (
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"strings"
)

const iamadminPageID = "iamadmin"

const iamadminPageJS = `
window.__page = function () {
  var accountsEl = document.getElementById('accounts');
  var keysEl = document.getElementById('keys');
  var keysTitle = document.getElementById('keys-title');
  var keysBar = document.getElementById('keys-bar');
  var keysBreadcrumb = document.getElementById('keys-breadcrumb');
  var keysCopy = document.getElementById('keys-copy');
  var keysCount = document.getElementById('keys-count');
  var createForm = document.getElementById('create-form');
  var createOut = document.getElementById('create-out');
  var createKeyForm = document.getElementById('create-key-form');
  var createKeyOut = document.getElementById('create-key-out');
  var state = { email: '' };
  var frozenEntry = null;
  var keysStaticHTML = keysEl.innerHTML;

  function hasItemRows(el) {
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

  function errorMessage(text) {
    try {
      var body = JSON.parse(text);
      if (body && body.error && body.error.message) return body.error.message;
    } catch (e) { /* not JSON */ }
    return text || 'request failed';
  }

  function del(url) {
    return fetch(url, { method: 'DELETE' }).then(function (r) {
      if (!r.ok) return r.text().then(function (t) { throw new Error(errorMessage(t)); });
      return r.json();
    });
  }

  function renderKeysBar(email) {
    keysBreadcrumb.innerHTML = '';
    keysBreadcrumb.appendChild(gcp.breadcrumb('Accounts', email));
    keysBar.hidden = false;
    keysCopy.innerHTML = '';
    keysCopy.appendChild(gcp.copyButton(email));
  }
  function hideKeysBar() {
    keysBar.hidden = true;
    keysBreadcrumb.innerHTML = '';
    keysCopy.innerHTML = '';
  }

  function loadAccounts() {
    var url = '/console/api/iamadmin/accounts';
    if (!hasItemRows(accountsEl)) gcp.listLoading(accountsEl);
    return gcp.getJSON(url).then(function (data) {
      var rows = data.accounts || [];
      accountsEl.innerHTML = '';
      if (rows.length === 0) {
        gcp.listEmpty(accountsEl, 'No service accounts yet.', '<code>gcloud iam service-accounts create &lt;account&gt;</code>');
        return;
      }
      rows.forEach(function (a) {
        var delBtn = gcp.el('button', { class: 'btn-destructive', text: 'delete' });
        gcp.confirmStep(delBtn, {
          question: function () {
            frozenEntry = { email: a.email };
            return 'Delete account ' + a.email + '?';
          },
          onConfirm: function () { return del('/console/api/iamadmin/accounts?email=' + encodeURIComponent(frozenEntry.email)); },
          onSuccess: function () {
            createOut.hidden = false;
            createOut.textContent = 'deleted ' + a.email;
            if (state.email === a.email) {
              state.email = '';
              keysEl.innerHTML = keysStaticHTML;
              keysCount.textContent = '';
              hideKeysBar();
              keysTitle.textContent = 'Keys';
            }
            loadAccounts().then(function () { setActive(accountsEl, state.email); });
          },
          onError: function (e) { createOut.hidden = false; createOut.textContent = 'error: ' + e.message; }
        });
        var meta = [a.displayName, a.uniqueId].filter(function (v) { return v; }).join(' · ');
        var row = gcp.listRow(a.email, meta, { active: state.email === a.email, chevron: true, full: a.email });
        row.dataset.key = a.email;
        row.appendChild(delBtn);
        row.addEventListener('click', function () {
          state.email = a.email;
          setActive(accountsEl, a.email);
          keysTitle.textContent = 'Keys';
          renderKeysBar(a.email);
          gcp.listLoading(keysEl);
          loadKeys();
        });
        accountsEl.appendChild(row);
      });
    }).catch(function (e) { gcp.listError(accountsEl, url, e.message); });
  }

  function keyIdCell(k) {
    var td = gcp.el('td');
    var span = gcp.el('span', { class: 'code' });
    span.innerHTML = gcp.code(k.keyId || '');
    td.appendChild(span);
    return td;
  }

  function loadKeys() {
    if (!state.email) return Promise.resolve();
    var url = '/console/api/iamadmin/keys?account=' + encodeURIComponent(state.email);
    if (!hasItemRows(keysEl)) gcp.listLoading(keysEl);
    return gcp.getJSON(url).then(function (data) {
      var rows = data.keys || [];
      keysEl.innerHTML = '';
      if (rows.length === 0) {
        gcp.listEmpty(keysEl, 'No keys yet.', '<code>gcloud iam service-accounts keys create &lt;key&gt; --iam-account &lt;email&gt;</code>');
        keysCount.textContent = '0 keys';
        return;
      }
      rows.forEach(function (k) {
        var delBtn = gcp.el('button', { class: 'btn-destructive', text: 'delete' });
        gcp.confirmStep(delBtn, {
          question: function () {
            frozenEntry = { account: state.email, keyId: k.keyId };
            return 'Delete key ' + k.keyId + '?';
          },
          onConfirm: function () { return del('/console/api/iamadmin/keys?account=' + encodeURIComponent(frozenEntry.account) + '&key=' + encodeURIComponent(frozenEntry.keyId)); },
          onSuccess: function () {
            createKeyOut.hidden = false;
            createKeyOut.textContent = 'deleted ' + k.keyId;
            loadKeys();
          },
          onError: function (e) { createKeyOut.hidden = false; createKeyOut.textContent = 'error: ' + e.message; }
        });
        var dlBtn = gcp.el('button', { class: 'secondary', text: 'download' });
        dlBtn.addEventListener('click', function () {
          window.open('/console/api/iamadmin/keys/' + encodeURIComponent(k.keyId) + '/credentials?account=' + encodeURIComponent(state.email), '_blank');
        });
        var afterTd = gcp.el('td');
        afterTd.appendChild(gcp.time(k.validAfterTime || ''));
        var beforeTd = gcp.el('td');
        beforeTd.appendChild(gcp.time(k.validBeforeTime || ''));
        var tr = gcp.el('tr', null, [
          keyIdCell(k),
          gcp.el('td', { text: k.keyAlgorithm || '' }),
          gcp.el('td', { text: k.keyType || '' }),
          afterTd,
          beforeTd,
          gcp.el('td', null, [delBtn, dlBtn]),
        ]);
        keysEl.appendChild(tr);
      });
      keysCount.textContent = rows.length + (rows.length === 1 ? ' key' : ' keys');
    }).catch(function (e) { gcp.listError(keysEl, url, e.message); });
  }

  createForm.addEventListener('submit', function (ev) {
    ev.preventDefault();
    var fd = new FormData(createForm);
    gcp.postJSON('/console/api/iamadmin/accounts', {
      accountId: fd.get('accountId') || '',
      displayName: fd.get('displayName') || '',
      description: fd.get('description') || '',
    }).then(function (r) {
      createOut.hidden = false;
      createOut.textContent = 'created ' + (r.email || '');
      return loadAccounts();
    }).catch(function (e) {
      createOut.hidden = false;
      createOut.textContent = 'error: ' + errorMessage(e.message);
    });
  });

  createKeyForm.addEventListener('submit', function (ev) {
    ev.preventDefault();
    if (!state.email) { createKeyOut.hidden = false; createKeyOut.textContent = 'select an account first'; return; }
    gcp.postJSON('/console/api/iamadmin/keys?account=' + encodeURIComponent(state.email), {}).then(function (r) {
      createKeyOut.hidden = false;
      createKeyOut.textContent = 'created key ' + (r.keyId || '');
      return loadKeys();
    }).catch(function (e) {
      createKeyOut.hidden = false;
      createKeyOut.textContent = 'error: ' + errorMessage(e.message);
    });
  });

  gcp.poll(function () {
    return loadAccounts().then(function () {
      setActive(accountsEl, state.email);
      if (state.email) return loadKeys();
    });
  }, 3000);
};
`

func (s *Service) pageIAMAdmin(w http.ResponseWriter, _ *http.Request) {
	s.render(w, "iamadmin.html", "IAM Admin", iamadminPageID, map[string]any{
		pageScriptKey: template.JS(iamadminPageJS),
	})
}

func (s *Service) apiIAMAdmin(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/console/api/iamadmin/")
	if strings.HasPrefix(rest, "keys/") && strings.HasSuffix(rest, "/credentials") {
		keyID := strings.TrimSuffix(strings.TrimPrefix(rest, "keys/"), "/credentials")
		s.apiIAMAdminCredentials(w, r, keyID)
		return
	}
	switch rest {
	case "accounts":
		s.apiIAMAdminAccounts(w, r)
	case "keys":
		s.apiIAMAdminKeys(w, r)
	default:
		http.NotFound(w, r)
	}
}

// adapterWriteErr maps an adapter error into the GCP-style error body
// via errors.As on interface{ StatusCode() int }; untyped errors map to 500.
func adapterWriteErr(w http.ResponseWriter, err error) {
	var coder interface{ StatusCode() int }
	code := http.StatusInternalServerError
	if errors.As(err, &coder) {
		code = coder.StatusCode()
	}
	writeErr(w, code, err.Error())
}

func (s *Service) apiIAMAdminAccounts(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		accounts, err := s.opts.IAMAdmin.ConsoleAccounts()
		if err != nil {
			adapterWriteErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"accounts": accounts})
	case http.MethodPost:
		var req struct {
			AccountID   string `json:"accountId"`
			DisplayName string `json:"displayName"`
			Description string `json:"description"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		account, err := s.opts.IAMAdmin.ConsoleCreateAccount(req.AccountID, req.DisplayName, req.Description)
		if err != nil {
			adapterWriteErr(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, account)
	case http.MethodDelete:
		email := r.URL.Query().Get("email")
		if email == "" {
			writeErr(w, http.StatusBadRequest, "email required")
			return
		}
		if err := s.opts.IAMAdmin.ConsoleDeleteAccount(email); err != nil {
			adapterWriteErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Service) apiIAMAdminKeys(w http.ResponseWriter, r *http.Request) {
	account := r.URL.Query().Get("account")
	key := r.URL.Query().Get("key")
	switch r.Method {
	case http.MethodGet:
		if account == "" {
			writeErr(w, http.StatusBadRequest, "account required")
			return
		}
		if key != "" {
			writeErr(w, http.StatusBadRequest, "key parameter not supported")
			return
		}
		keys, err := s.opts.IAMAdmin.ConsoleKeys(account)
		if err != nil {
			adapterWriteErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"keys": keys})
	case http.MethodPost:
		if account == "" {
			writeErr(w, http.StatusBadRequest, "account required")
			return
		}
		created, err := s.opts.IAMAdmin.ConsoleCreateKey(account)
		if err != nil {
			adapterWriteErr(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, created)
	case http.MethodDelete:
		if account == "" || key == "" {
			writeErr(w, http.StatusBadRequest, "account and key required")
			return
		}
		if err := s.opts.IAMAdmin.ConsoleDeleteKey(account, key); err != nil {
			adapterWriteErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// apiIAMAdminCredentials serves the decoded credentials file. keyID comes
// from the sub-path form /keys/<key>/credentials.
func (s *Service) apiIAMAdminCredentials(w http.ResponseWriter, r *http.Request, keyID string) {
	account := r.URL.Query().Get("account")
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "GET required")
		return
	}
	if account == "" || keyID == "" {
		writeErr(w, http.StatusBadRequest, "account and key required")
		return
	}
	data, filename, err := s.opts.IAMAdmin.ConsoleCredentials(account, keyID)
	if err != nil {
		adapterWriteErr(w, err)
		return
	}
	var cred any
	if err := json.Unmarshal(data, &cred); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", "attachment; filename="+filename)
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(cred)
}

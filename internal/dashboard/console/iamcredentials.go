package console

import (
	"encoding/json"
	"html/template"
	"net/http"
	"strings"
)

const iamcredentialsPageJS = `
window.__page = function () {
  var accessForm = document.getElementById('access-form');
  var accessOut = document.getElementById('access-out');
  var accessCopy = document.getElementById('access-copy');
  var accessExpireRow = document.getElementById('access-expire-row');
  var accessExpire = document.getElementById('access-expire');
  var idForm = document.getElementById('id-form');
  var tokenOut = document.getElementById('token-out');
  var tokenCopy = document.getElementById('token-copy');
  var claimsOut = document.getElementById('claims-out');

  function show(el, text) {
    el.hidden = false;
    el.textContent = text;
  }

  function errorMessage(text) {
    try {
      var body = JSON.parse(text);
      if (body && body.error && body.error.message) return body.error.message;
    } catch (e) { /* not JSON */ }
    return text || 'request failed';
  }

  function renderToken(pre, copyWrap, value) {
    pre.hidden = false;
    pre.innerHTML = '';
    var span = gcp.el('span', { class: 'code' });
    span.innerHTML = gcp.code(value);
    pre.appendChild(span);
    copyWrap.hidden = false;
    copyWrap.innerHTML = '';
    copyWrap.appendChild(gcp.copyButton(value));
  }

  accessForm.addEventListener('submit', function (ev) {
    ev.preventDefault();
    var fd = new FormData(accessForm);
    gcp.postJSON('/console/api/iamcredentials/access-token', {
      email: fd.get('email') || '',
    }).then(function (r) {
      renderToken(accessOut, accessCopy, r.accessToken || '');
      accessExpireRow.hidden = false;
      accessExpire.innerHTML = 'expires ';
      accessExpire.appendChild(gcp.time(r.expireTime || ''));
    }).catch(function (e) {
      accessCopy.hidden = true;
      accessExpireRow.hidden = true;
      show(accessOut, 'error: ' + errorMessage(e.message));
    });
  });

  idForm.addEventListener('submit', function (ev) {
    ev.preventDefault();
    var fd = new FormData(idForm);
    gcp.postJSON('/console/api/iamcredentials/id-token', {
      email: fd.get('email') || '',
      audience: fd.get('audience') || '',
      includeEmail: fd.get('includeEmail') === 'on',
    }).then(function (r) {
      renderToken(tokenOut, tokenCopy, r.token || '');
      show(claimsOut, JSON.stringify(r.claims || {}, null, 2));
    }).catch(function (e) {
      tokenCopy.hidden = true;
      show(tokenOut, 'error: ' + errorMessage(e.message));
      claimsOut.hidden = true;
    });
  });
};
`

func (s *Service) pageIAMCredentials(w http.ResponseWriter, _ *http.Request) {
	s.render(w, "iamcredentials.html", "IAM Credentials", "iamcredentials", map[string]any{
		pageScriptKey: template.JS(iamcredentialsPageJS),
	})
}

func (s *Service) apiIAMCredentials(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/console/api/iamcredentials/")
	switch rest {
	case "access-token":
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, "POST required")
			return
		}
		var req struct {
			Email string `json:"email"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid json")
			return
		}
		out, err := s.opts.IAMCredentials.ConsoleAccessToken(req.Email)
		if err != nil {
			adapterWriteErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	case "id-token":
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, "POST required")
			return
		}
		var req struct {
			Email        string `json:"email"`
			Audience     string `json:"audience"`
			IncludeEmail bool   `json:"includeEmail"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid json")
			return
		}
		out, err := s.opts.IAMCredentials.ConsoleIDToken(req.Email, req.Audience, req.IncludeEmail)
		if err != nil {
			adapterWriteErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	default:
		writeErr(w, http.StatusNotFound, "not found")
	}
}

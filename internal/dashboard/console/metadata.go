package console

import (
	"encoding/json"
	"html/template"
	"net/http"
	"strings"
)

const metadataPageID = "metadata"
const keyStatus = "status"

const metadataPageJS = `
window.__page = function () {
  var projEl = document.getElementById('proj');
  var numEl = document.getElementById('numeric-project');
  var emailEl = document.getElementById('sa-email');
  var identityEl = document.getElementById('identity');
  var jwksBody = document.getElementById('jwks-body');
  var jwksCount = document.getElementById('jwks-count');
  var tokenOut = document.getElementById('token-out');
  var tokenCopyEl = document.getElementById('token-copy');
  var idOut = document.getElementById('idtoken-out');
  var idCopyEl = document.getElementById('id-copy');
  var claimsOut = document.getElementById('claims-out');
  var claimsCopyEl = document.getElementById('claims-copy');
  var crumbEl = document.getElementById('id-crumb');
  crumbEl.appendChild(gcp.breadcrumb('Metadata', 'ID token'));

  function renderIdentity(d) {
    identityEl.innerHTML = '';
    var aliases = (d.aliases || []).join(', ');
    if (aliases) identityEl.appendChild(gcp.listRow('Aliases', aliases, { full: aliases }));
    var kid = d.kid || '';
    if (kid) identityEl.appendChild(gcp.listRow('kid', kid, { full: kid }));
    (d.scopes || []).forEach(function (sc) {
      if (!sc) return;
      identityEl.appendChild(gcp.listRow(sc, '', { full: sc }));
    });
  }
  function codeCell(value) {
    if (value == null || value === '') return gcp.el('td', { text: '-' });
    var span = gcp.el('span', { class: 'code' });
    span.innerHTML = gcp.code(value);
    return gcp.el('td', null, [span]);
  }
  function loadStatus() {
    return gcp.getJSON('/console/api/metadata/status').then(function (d) {
      projEl.textContent = d.project || '-';
      numEl.textContent = d.numericProjectId || '-';
      emailEl.textContent = d.email || '-';
      renderIdentity(d);
    });
  }
  gcp.poll(loadStatus, 3000);

  var jwksUrl = '/console/api/metadata/jwks';
  function hasItems() {
    for (var i = 0; i < jwksBody.children.length; i++) {
      if (!jwksBody.children[i].classList.contains('list-state')) return true;
    }
    return false;
  }
  if (!hasItems()) gcp.listLoading(jwksBody);
  gcp.getJSON(jwksUrl).then(function (d) {
    var keys = d.keys || [];
    jwksCount.textContent = keys.length + (keys.length === 1 ? ' key' : ' keys');
    if (!keys.length) {
      gcp.listEmpty(jwksBody, 'No signing keys yet.', 'Read them from <code>/computeMetadata/v1/jwks</code>.');
      return;
    }
    var k = keys[0];
    if (!k) return;
    jwksBody.innerHTML = '';
    jwksBody.appendChild(gcp.el('tr', {}, [
      gcp.el('td', { text: 'kid' }), codeCell(k.kid),
    ]));
    jwksBody.appendChild(gcp.el('tr', {}, [
      gcp.el('td', { text: 'alg' }), codeCell(k.alg),
    ]));
    jwksBody.appendChild(gcp.el('tr', {}, [
      gcp.el('td', { text: 'kty' }), codeCell(k.kty),
    ]));
    jwksBody.appendChild(gcp.el('tr', {}, [
      gcp.el('td', { text: 'n' }), codeCell(k.n),
    ]));
    jwksBody.appendChild(gcp.el('tr', {}, [
      gcp.el('td', { text: 'e' }), codeCell(k.e),
    ]));
  }).catch(function (e) {
    gcp.listError(jwksBody, jwksUrl, e.message);
  });

  document.getElementById('token-btn').addEventListener('click', function () {
    tokenOut.textContent = 'fetching…';
    tokenCopyEl.innerHTML = '';
    gcp.getJSON('/console/api/metadata/token').then(function (d) {
      var text = JSON.stringify({
        access_token: d.accessToken || '',
        expires_in: d.expiresIn,
        token_type: d.tokenType || '',
      }, null, 2);
      tokenOut.textContent = text;
      tokenCopyEl.appendChild(gcp.copyButton(text));
    }).catch(function (e) { tokenOut.textContent = 'error: ' + e.message; });
  });

  document.getElementById('id-form').addEventListener('submit', function (ev) {
    ev.preventDefault();
    var fd = new FormData(ev.target);
    var audience = (fd.get('audience') || '').trim();
    if (!audience) {
      claimsOut.textContent = 'audience is required';
      idOut.textContent = '';
      idCopyEl.innerHTML = '';
      claimsCopyEl.innerHTML = '';
      return;
    }
    idOut.textContent = 'signing…';
    idCopyEl.innerHTML = '';
    claimsOut.textContent = '';
    claimsCopyEl.innerHTML = '';
    gcp.postJSON('/console/api/metadata/id-token', {
      audience: audience,
      sub: fd.get('sub') || '',
      email: fd.get('email') || '',
    }).then(function (d) {
      var token = d.token || '';
      idOut.textContent = token;
      if (token) idCopyEl.appendChild(gcp.copyButton(token));
      var claimsText = JSON.stringify(d.claims || {}, null, 2);
      claimsOut.textContent = claimsText;
      claimsCopyEl.appendChild(gcp.copyButton(claimsText));
    }).catch(function (e) {
      idOut.textContent = '';
      idCopyEl.innerHTML = '';
      var msg = e.message;
      try {
        msg = JSON.parse(e.message).error.message;
      } catch (_) { /* keep raw */ }
      claimsOut.textContent = 'error: ' + msg;
      claimsCopyEl.innerHTML = '';
    });
  });
};
`

func (s *Service) pageMetadata(w http.ResponseWriter, _ *http.Request) {
	s.render(w, "metadata.html", "Metadata", metadataPageID, map[string]any{
		pageScriptKey: template.JS(metadataPageJS),
	})
}

type metadataIDTokenReq struct {
	Audience string `json:"audience"`
	Sub      string `json:"sub"`
	Email    string `json:"email"`
}

func (s *Service) apiMetadata(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/console/api/metadata/")
	switch rest {
	case keyStatus:
		writeJSON(w, http.StatusOK, s.opts.Metadata.ConsoleStatus())
	case "token":
		writeJSON(w, http.StatusOK, s.opts.Metadata.ConsoleAccessToken())
	case "id-token":
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, "POST required")
			return
		}
		var req metadataIDTokenReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if strings.TrimSpace(req.Audience) == "" {
			writeErr(w, http.StatusBadRequest, "non-empty audience parameter required")
			return
		}
		token, claims, err := s.opts.Metadata.ConsoleIDToken(req.Audience, req.Sub, req.Email)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"token": token, "claims": claims})
	case "jwks":
		writeJSON(w, http.StatusOK, s.opts.Metadata.ConsoleJWKS())
	default:
		writeErr(w, http.StatusNotFound, "unknown metadata endpoint")
	}
}

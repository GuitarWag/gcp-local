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
  var aliasEl = document.getElementById('aliases');
  var scopeEl = document.getElementById('scopes');
  var kidEl = document.getElementById('kid');
  var jwksBody = document.getElementById('jwks-body');
  var tokenOut = document.getElementById('token-out');
  var idOut = document.getElementById('idtoken-out');
  var claimsOut = document.getElementById('claims-out');

  function loadStatus() {
    return gcp.getJSON('/console/api/metadata/status').then(function (d) {
      projEl.textContent = d.project || '-';
      numEl.textContent = d.numericProjectId || '-';
      emailEl.textContent = d.email || '-';
      aliasEl.textContent = (d.aliases || []).join(', ') || '-';
      var scopes = d.scopes || [];
      scopeEl.innerHTML = '';
      if (!scopes.length) {
        scopeEl.appendChild(gcp.el('li', { text: '-' }));
      }
      scopes.forEach(function (sc) {
        scopeEl.appendChild(gcp.el('li', { text: sc }));
      });
      kidEl.textContent = d.kid || '-';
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
    if (!keys.length) {
      gcp.listEmpty(jwksBody, 'No signing keys yet.', 'Read them from <code>/computeMetadata/v1/jwks</code>.');
      return;
    }
    var k = keys[0];
    jwksBody.innerHTML = '';
    [['kid', k.kid || '-'], ['alg', k.alg || '-'], ['kty', k.kty || '-'], ['n', k.n || '-'], ['e', k.e || '-']].forEach(function (r) {
      jwksBody.appendChild(gcp.el('tr', {}, [
        gcp.el('td', { text: r[0] }), gcp.el('td', { text: r[1] }),
      ]));
    });
  }).catch(function (e) {
    gcp.listError(jwksBody, jwksUrl, e.message);
  });

  document.getElementById('token-btn').addEventListener('click', function () {
    tokenOut.textContent = 'fetching…';
    gcp.getJSON('/console/api/metadata/token').then(function (d) {
      tokenOut.textContent = JSON.stringify({
        access_token: d.accessToken || '',
        expires_in: d.expiresIn,
        token_type: d.tokenType || '',
      }, null, 2);
    }).catch(function (e) { tokenOut.textContent = 'error: ' + e.message; });
  });

  document.getElementById('id-form').addEventListener('submit', function (ev) {
    ev.preventDefault();
    var fd = new FormData(ev.target);
    var audience = (fd.get('audience') || '').trim();
    if (!audience) {
      claimsOut.textContent = 'audience is required';
      idOut.textContent = '';
      return;
    }
    idOut.textContent = 'signing…';
    claimsOut.textContent = '';
    gcp.postJSON('/console/api/metadata/id-token', {
      audience: audience,
      sub: fd.get('sub') || '',
      email: fd.get('email') || '',
    }).then(function (d) {
      idOut.textContent = d.token || '';
      claimsOut.textContent = JSON.stringify(d.claims || {}, null, 2);
    }).catch(function (e) {
      idOut.textContent = '';
      var msg = e.message;
      try {
        msg = JSON.parse(e.message).error.message;
      } catch (_) { /* keep raw */ }
      claimsOut.textContent = 'error: ' + msg;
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

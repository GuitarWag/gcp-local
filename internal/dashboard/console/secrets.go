package console

import (
	"html/template"
	"net/http"
	"strings"
)

const secretsPageJS = `
window.__page = function () {
  var secEl = document.getElementById('secrets');
  var verEl = document.getElementById('versions');
  var verTitle = document.getElementById('versions-title');
  var payloadTitle = document.getElementById('payload-title');
  var payloadBar = document.getElementById('payload-bar');
  var payloadMeta = document.getElementById('payload-meta');
  var payloadCopy = document.getElementById('payload-copy');
  var payloadEl = document.getElementById('payload');
  var versionsCount = document.getElementById('versions-count');
  var versionsBreadcrumb = document.getElementById('versions-breadcrumb');
  var secretsURL = '/console/api/secrets/secrets';
  function versionsURL(secret) {
    return '/console/api/secrets/versions?secret=' + encodeURIComponent(secret);
  }
  var state = { secret: '' };

  function showingItems(el) {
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

  function hidePayload() {
    payloadBar.hidden = true;
    payloadMeta.textContent = '';
    payloadCopy.innerHTML = '';
  }

  function loadSecrets() {
    if (!showingItems(secEl)) gcp.listLoading(secEl);
    return gcp.getJSON(secretsURL).then(function (data) {
      var secrets = data.secrets || [];
      if (secrets.length === 0) {
        gcp.listEmpty(secEl, 'No secrets yet.', '<code>gcloud secrets create &lt;secret&gt;</code>');
        return;
      }
      secEl.innerHTML = '';
      secrets.forEach(function (s) {
        var meta = s.createTime ? gcp.time(s.createTime, { relative: true }).textContent : '';
        var row = gcp.listRow(s.id, meta, { full: s.name, active: state.secret === s.name, chevron: true });
        row.dataset.key = s.name;
        row.addEventListener('click', function () {
          state.secret = s.name;
          setActive(secEl, s.name);
          verTitle.textContent = 'Versions';
          hidePayload();
          payloadEl.textContent = 'Reveal a version to see its payload.';
          versionsBreadcrumb.innerHTML = '';
          versionsBreadcrumb.appendChild(gcp.breadcrumb('Secrets', s.id));
          versionsBreadcrumb.hidden = false;
          gcp.listLoading(verEl);
          loadVersions();
        });
        secEl.appendChild(row);
      });
    }).catch(function (e) {
      gcp.listError(secEl, secretsURL, e.message);
    });
  }
  function loadVersions() {
    if (!state.secret) return;
    if (!showingItems(verEl)) gcp.listLoading(verEl);
    return gcp.getJSON(versionsURL(state.secret)).then(function (data) {
      var versions = data.versions || [];
      if (versions.length === 0) {
        gcp.listEmpty(verEl, 'No versions yet.', '<code>gcloud secrets versions add &lt;secret&gt;</code>');
        if (versionsCount) versionsCount.textContent = '0 versions';
        return;
      }
      verEl.innerHTML = '';
      versions.forEach(function (v) {
        var btn = gcp.el('button', { class: 'secondary', text: 'reveal' });
        btn.addEventListener('click', function () { revealPayload(v.version); });
        var createTd = gcp.el('td');
        createTd.appendChild(gcp.time(v.createTime || ''));
        var tr = gcp.el('tr', null, [
          gcp.el('td', { class: 'num', text: String(v.version) }),
          gcp.el('td', { text: v.state || '' }),
          createTd,
          gcp.el('td', null, [btn]),
        ]);
        verEl.appendChild(tr);
      });
      if (versionsCount) versionsCount.textContent = versions.length + (versions.length === 1 ? ' version' : ' versions');
    }).catch(function (e) {
      gcp.listError(verEl, versionsURL(state.secret), e.message);
    });
  }
  function revealPayload(v) {
    payloadTitle.textContent = 'Payload · version ' + v;
    return gcp.getJSON('/console/api/secrets/payload?secret=' + encodeURIComponent(state.secret) + '&version=' + encodeURIComponent(String(v))).then(function (data) {
      payloadEl.textContent = data.payload || '';
      payloadMeta.textContent = 'version ' + v;
      payloadCopy.innerHTML = '';
      payloadCopy.appendChild(gcp.copyButton(data.payload || ''));
      payloadBar.hidden = false;
    }).catch(function (e) { payloadEl.textContent = 'error: ' + e.message; });
  }
  loadSecrets();
};
`

func (s *Service) pageSecrets(w http.ResponseWriter, _ *http.Request) {
	s.render(w, "secrets.html", "Secret Manager", "secrets", map[string]any{
		"PageScript": template.JS(secretsPageJS),
	})
}

func (s *Service) apiSecrets(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/console/api/secrets/")
	switch rest {
	case "secrets":
		secrets, err := s.opts.Secrets.ConsoleSecrets()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"secrets": secrets})
	case "versions":
		secret := r.URL.Query().Get("secret")
		if secret == "" {
			writeErr(w, http.StatusBadRequest, "secret required")
			return
		}
		vers, err := s.opts.Secrets.ConsoleVersions(secret)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"versions": vers})
	case "payload":
		secret := r.URL.Query().Get("secret")
		version := r.URL.Query().Get("version")
		if secret == "" || version == "" {
			writeErr(w, http.StatusBadRequest, "secret and version required")
			return
		}
		payload, err := s.opts.Secrets.ConsoleVersionPayload(secret, version)
		if err != nil {
			writeErr(w, http.StatusNotFound, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"payload": payload})
	default:
		http.NotFound(w, r)
	}
}

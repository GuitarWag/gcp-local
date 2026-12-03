package console

import (
	"html/template"
	"net/http"
	"strings"
)

const serviceusagePageID = "serviceusage"

const serviceusagePageJS = `
window.__page = function () {
  var tEl = document.getElementById('services');
  var errorEl = document.getElementById('error-note');
  var countEl = document.getElementById('result-count');
  var servicesURL = '/console/api/serviceusage/services';

  function showingItems(el) {
    for (var i = 0; i < el.children.length; i++) {
      if (!el.children[i].classList.contains('list-state')) return true;
    }
    return false;
  }
  function pillClass(state) {
    return state === 'ENABLED' ? 'ok' : 'muted';
  }
  function errorMessage(err) {
    var text = String(err && err.message ? err.message : err || '');
    try {
      var body = JSON.parse(text);
      if (body && body.error && body.error.message) return body.error.message;
    } catch (e) { /* not JSON */ }
    return text || 'request failed';
  }
  function showError(msg) {
    errorEl.hidden = false;
    errorEl.textContent = msg;
  }
  function clearError() {
    errorEl.hidden = true;
    errorEl.textContent = '';
  }
  function renderCount(n) {
    countEl.textContent = n + ' ' + (n === 1 ? 'service' : 'services');
  }
  function rowEl(row) {
    var tr = gcp.el('tr');
    tr.appendChild(gcp.el('td', { class: 'mono', html: gcp.code(row.name || '') }));
    tr.appendChild(gcp.el('td', { text: row.title || '-' }));
    tr.appendChild(gcp.el('td', null, [gcp.el('span', { class: 'pill ' + pillClass(row.state), text: row.state || 'unknown' })]));
    var actionTd = gcp.el('td');
    var enabled = (row.state || '') === 'ENABLED';
    var btn = gcp.el('button', { class: 'secondary', text: enabled ? 'Disable' : 'Enable' });
    btn.addEventListener('click', function () {
      btn.disabled = true;
      clearError();
      var endpoint = enabled ? '/console/api/serviceusage/disable' : '/console/api/serviceusage/enable';
      gcp.postJSON(endpoint + '?service=' + encodeURIComponent(row.name), {})
        .then(function (updated) {
          tr.replaceWith(rowEl(updated));
        })
        .catch(function (err) {
          showError(errorMessage(err));
          btn.disabled = false;
        });
    });
    actionTd.appendChild(btn);
    tr.appendChild(actionTd);
    return tr;
  }
  function load() {
    if (!showingItems(tEl)) gcp.listLoading(tEl);
    return gcp.getJSON(servicesURL).then(function (data) {
      var services = data.services || [];
      if (services.length === 0) {
        gcp.listEmpty(tEl, 'No services yet.', '<code>gcloud services enable &lt;service&gt;</code>');
        renderCount(0);
        return;
      }
      renderCount(services.length);
      tEl.innerHTML = '';
      services.forEach(function (s) {
        tEl.appendChild(rowEl(s));
      });
    }).catch(function (e) {
      gcp.listError(tEl, servicesURL, e.message);
    });
  }
  gcp.poll(load, 3000);
};
`

func (s *Service) pageServiceUsage(w http.ResponseWriter, _ *http.Request) {
	s.render(w, "serviceusage.html", "Service Usage", serviceusagePageID, map[string]any{
		pageScriptKey: template.JS(serviceusagePageJS),
	})
}

func (s *Service) apiServiceUsage(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/console/api/serviceusage/")
	switch rest {
	case "services":
		if r.Method != http.MethodGet {
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		services, err := s.opts.ServiceUsage.ConsoleServices()
		if err != nil {
			adapterWriteErr(w, err)
			return
		}
		if services == nil {
			services = []map[string]any{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"services": services})
		return
	case "enable", "disable":
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		name := strings.TrimSpace(r.URL.Query().Get("service"))
		if name == "" {
			writeErr(w, http.StatusBadRequest, "missing ?service=<name>")
			return
		}
		var row map[string]any
		var err error
		if rest == "enable" {
			row, err = s.opts.ServiceUsage.ConsoleEnableService(name)
		} else {
			row, err = s.opts.ServiceUsage.ConsoleDisableService(name)
		}
		if err != nil {
			adapterWriteErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, row)
		return
	default:
		http.NotFound(w, r)
		return
	}
}

package console

import (
	"html/template"
	"net/http"
	"strings"
)

const cloudbuildPageID = "cloudbuild"

// buildsSeg is the builds path segment used in the routing comparisons.
const buildsSeg = "builds"

const cloudbuildPageJS = `
window.__page = function () {
  var tEl = document.getElementById('builds');

  function pillClass(status) {
    switch (status) {
      case 'SUCCESS': return 'ok';
      case 'CANCELLED': return 'error';
      case 'WORKING': return 'warn';
      default: return 'starting';
    }
  }
  function isTerminal(status) {
    return status === 'SUCCESS' || status === 'CANCELLED';
  }
  function fmt(v) { return v || '-'; }

  function renderRow(b) {
    var id = b.id || '';
    var tr = gcp.el('tr');
    var idTd = gcp.el('td', { text: id.length > 12 ? id.slice(0, 12) + '…' : id });
    idTd.title = id;
    tr.appendChild(idTd);
    tr.appendChild(gcp.el('td', null, [gcp.el('span', { class: 'pill ' + pillClass(b.status), text: b.status || 'unknown' })]));
    tr.appendChild(gcp.el('td', { text: fmt(b.createTime) }));
    tr.appendChild(gcp.el('td', { text: fmt(b.startTime) }));
    tr.appendChild(gcp.el('td', { text: fmt(b.finishTime) }));
    tr.appendChild(gcp.el('td', { text: fmt(b.timeout) }));
    var cancelTd = gcp.el('td');
    var btn = gcp.el('button', { class: 'secondary', text: 'Cancel' });
    if (isTerminal(b.status)) {
      btn.disabled = true;
    } else {
      btn.addEventListener('click', function () {
        btn.disabled = true;
        gcp.postJSON('/console/api/cloudbuild/builds/' + encodeURIComponent(b.id) + '/cancel', {})
          .then(function (row) {
            tr.replaceWith(renderRow(row));
          })
          .catch(function () {
            btn.disabled = false;
          });
      });
    }
    cancelTd.appendChild(btn);
    tr.appendChild(cancelTd);
    return tr;
  }

  function hasItemRows(el) {
    if (!el) return false;
    for (var i = 0; i < el.children.length; i++) {
      if (!el.children[i].classList.contains('list-state')) return true;
    }
    return false;
  }

  function load() {
    var url = '/console/api/cloudbuild/builds';
    if (!hasItemRows(tEl)) gcp.listLoading(tEl);
    return gcp.getJSON(url).then(function (data) {
      var builds = data.builds || [];
      if (builds.length === 0) {
        gcp.listEmpty(tEl, 'No builds yet.', '<code>gcloud builds submit --config &lt;config&gt;</code>');
        return;
      }
      tEl.innerHTML = '';
      builds.forEach(function (b) {
        tEl.appendChild(renderRow(b));
      });
    }).catch(function (e) {
      gcp.listError(tEl, url, e.message);
    });
  }
  gcp.poll(load, 3000);
};
`

func (s *Service) pageCloudBuild(w http.ResponseWriter, _ *http.Request) {
	s.render(w, "cloudbuild.html", "Cloud Build", cloudbuildPageID, map[string]any{
		pageScriptKey: template.JS(cloudbuildPageJS),
	})
}

func (s *Service) apiCloudBuild(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/console/api/cloudbuild/")
	switch {
	case rest == buildsSeg:
		if r.Method != http.MethodGet {
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		builds, err := s.opts.CloudBuild.ConsoleBuilds()
		if err != nil {
			adapterWriteErr(w, err)
			return
		}
		if builds == nil {
			builds = []map[string]any{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"builds": builds})
		return
	case strings.HasSuffix(rest, "/cancel"):
		parts := strings.Split(rest, "/")
		if len(parts) == 3 && parts[0] == buildsSeg && parts[2] == "cancel" && parts[1] != "" {
			if r.Method != http.MethodPost {
				writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			row, err := s.opts.CloudBuild.ConsoleCancelBuild(parts[1])
			if err != nil {
				adapterWriteErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, row)
			return
		}
		http.NotFound(w, r)
		return
	default:
		http.NotFound(w, r)
		return
	}
}

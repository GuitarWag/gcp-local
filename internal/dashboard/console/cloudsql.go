package console

import (
	"html/template"
	"net/http"
	"strings"
)

const apiDatabases = "databases"

const cloudsqlPageJS = `
window.__page = function () {
  var tEl = document.getElementById('instances');
  var databasesTbody = document.getElementById('databases-body');
  var databasesEmpty = document.getElementById('databases-empty');
  var backupTbody = document.getElementById('backup-runs-body');
  var backupEmpty = document.getElementById('backup-runs-empty');
  var instancesCount = document.getElementById('instances-count');
  var databasesCount = document.getElementById('databases-count');
  var backupRunsCount = document.getElementById('backup-runs-count');
  var state = { instance: '' };

  function setActiveRow(name) {
    Array.prototype.forEach.call(tEl.children, function (tr) {
      tr.classList.toggle('active', tr.dataset.name === name);
    });
  }
  function tsCell(v) {
    var td = gcp.el('td');
    if (v) td.appendChild(gcp.time(v));
    else td.textContent = '-';
    return td;
  }

  function renderDatabases(rows) {
    databasesTbody.innerHTML = '';
    rows.forEach(function (d) {
      var tr = gcp.el('tr');
      tr.appendChild(gcp.el('td', { html: gcp.code(d.name || '') }));
      tr.appendChild(gcp.el('td', { text: d.charset || '' }));
      tr.appendChild(gcp.el('td', { text: d.collation || '' }));
      databasesTbody.appendChild(tr);
    });
    databasesCount.textContent = rows.length + (rows.length === 1 ? ' database' : ' databases');
    databasesEmpty.textContent = 'no databases';
    databasesEmpty.hidden = rows.length > 0;
  }

  function renderBackupRuns(rows) {
    backupTbody.innerHTML = '';
    rows.forEach(function (r) {
      var tr = gcp.el('tr');
      tr.appendChild(gcp.el('td', { class: 'num', html: gcp.code(String(r.id || '')) }));
      tr.appendChild(gcp.el('td', { text: r.type || '' }));
      tr.appendChild(gcp.el('td', { text: r.status || '' }));
      tr.appendChild(gcp.el('td', { text: r.description || '' }));
      tr.appendChild(gcp.el('td', { text: r.databaseVersion || '' }));
      tr.appendChild(tsCell(r.enqueuedTime));
      tr.appendChild(tsCell(r.startTime));
      tr.appendChild(tsCell(r.endTime));
      backupTbody.appendChild(tr);
    });
    backupRunsCount.textContent = rows.length + (rows.length === 1 ? ' backup run' : ' backup runs');
    backupEmpty.textContent = 'no backup runs';
    backupEmpty.hidden = rows.length > 0;
  }

  function showSelectHint() {
    databasesTbody.innerHTML = '';
    backupTbody.innerHTML = '';
    databasesCount.textContent = '';
    backupRunsCount.textContent = '';
    databasesEmpty.textContent = 'select an instance to view databases';
    databasesEmpty.hidden = false;
    backupEmpty.textContent = 'select an instance to view backup runs';
    backupEmpty.hidden = false;
  }

  function loadDetails(name) {
    var dbReq = gcp.getJSON('/console/api/cloudsql/databases?instance=' + encodeURIComponent(name));
    var brReq = gcp.getJSON('/console/api/cloudsql/backup-runs?instance=' + encodeURIComponent(name));
    return Promise.all([dbReq, brReq]).then(function (pairs) {
      renderDatabases((pairs[0] && pairs[0].databases) || []);
      renderBackupRuns((pairs[1] && pairs[1].backupRuns) || []);
    }).catch(function () { showSelectHint(); });
  }

  function selectInstance(name) {
    state.instance = name;
    setActiveRow(name);
    loadDetails(name);
  }

  function load() {
    return gcp.getJSON('/console/api/cloudsql/instances').then(function (data) {
      tEl.innerHTML = '';
      var instances = data.instances || [];
      instances.forEach(function (i) {
        var tr = gcp.el('tr');
        tr.dataset.name = i.name || '';
        tr.style.cursor = 'pointer';
        if (i.name === state.instance) tr.classList.add('active');
        tr.addEventListener('click', function () { selectInstance(i.name); });
        tr.appendChild(gcp.el('td', { html: gcp.code(i.name || '') }));
        tr.appendChild(gcp.el('td', { text: i.engine || '-' }));
        tr.appendChild(gcp.el('td', { text: String(i.port || ''), class: 'num' }));
        tr.appendChild(gcp.el('td', { html: gcp.code(i.database || '') }));
        tr.appendChild(gcp.el('td', null, [gcp.el('span', { class: 'pill ' + (i.state === 'RUNNABLE' ? 'ok' : 'muted'), text: i.state || 'unknown' })]));
        tEl.appendChild(tr);
      });
      instancesCount.textContent = instances.length + (instances.length === 1 ? ' instance' : ' instances');
      var names = instances.map(function (i) { return i.name; });
      if (state.instance && names.indexOf(state.instance) < 0) {
        state.instance = '';
        showSelectHint();
      }
    });
  }
  gcp.poll(load, 3000);
  showSelectHint();
};
`

func (s *Service) pageCloudSQL(w http.ResponseWriter, _ *http.Request) {
	s.render(w, "cloudsql.html", "Cloud SQL", "cloudsql", map[string]any{
		"PageScript": template.JS(cloudsqlPageJS),
	})
}

func (s *Service) apiCloudSQL(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/console/api/cloudsql/")
	switch rest {
	case "instances":
		insts, err := s.opts.CloudSQL.ConsoleInstances()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"instances": insts})
	case apiDatabases:
		if r.Method != http.MethodGet {
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		instance := r.URL.Query().Get("instance")
		if instance == "" {
			writeErr(w, http.StatusBadRequest, "instance required")
			return
		}
		rows, err := s.opts.CloudSQL.ConsoleDatabases(instance)
		if err != nil {
			adapterWriteErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{apiDatabases: rows})
	case "backup-runs":
		if r.Method != http.MethodGet {
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		instance := r.URL.Query().Get("instance")
		if instance == "" {
			writeErr(w, http.StatusBadRequest, "instance required")
			return
		}
		rows, err := s.opts.CloudSQL.ConsoleBackupRuns(instance)
		if err != nil {
			adapterWriteErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"backupRuns": rows})
	default:
		http.NotFound(w, r)
	}
}

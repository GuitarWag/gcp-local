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
  var backupTbody = document.getElementById('backup-runs-body');
  var instancesCount = document.getElementById('instances-count');
  var databasesCount = document.getElementById('databases-count');
  var backupRunsCount = document.getElementById('backup-runs-count');
  var state = { instance: '' };
  var detailsStop = null;

  var INSTANCES_URL = '/console/api/cloudsql/instances';
  var INSTANCES_SENTENCE = 'No instances yet.';
  var INSTANCES_HINT = '<code>gcloud sql instances create &lt;instance&gt;</code>';
  var DATABASES_STATIC_SENTENCE = 'Select an instance to see its databases.';
  var DATABASES_STATIC_HINT = '<code>gcloud sql databases create &lt;database&gt; --instance &lt;instance&gt;</code>';
  var DATABASES_EMPTY_SENTENCE = 'No databases yet.';
  var BACKUP_STATIC_SENTENCE = 'Select an instance to see its backup runs.';
  var BACKUP_STATIC_HINT = '<code>gcloud sql backups create --instance &lt;instance&gt;</code>';
  var BACKUP_EMPTY_SENTENCE = 'No backup runs yet.';

  function hasRows(tbody) {
    return tbody.querySelector('tr:not(.list-state)') !== null;
  }

  function staticGated() {
    gcp.listEmpty(databasesTbody, DATABASES_STATIC_SENTENCE, DATABASES_STATIC_HINT);
    gcp.listEmpty(backupTbody, BACKUP_STATIC_SENTENCE, BACKUP_STATIC_HINT);
  }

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
    if (rows.length === 0) {
      gcp.listEmpty(databasesTbody, DATABASES_EMPTY_SENTENCE, DATABASES_STATIC_HINT);
      databasesCount.textContent = '0 databases';
      return;
    }
    databasesTbody.innerHTML = '';
    rows.forEach(function (d) {
      var tr = gcp.el('tr');
      tr.appendChild(gcp.el('td', { html: gcp.code(d.name || '') }));
      tr.appendChild(gcp.el('td', { text: d.charset || '' }));
      tr.appendChild(gcp.el('td', { text: d.collation || '' }));
      databasesTbody.appendChild(tr);
    });
    databasesCount.textContent = rows.length + (rows.length === 1 ? ' database' : ' databases');
  }

  function renderBackupRuns(rows) {
    if (rows.length === 0) {
      gcp.listEmpty(backupTbody, BACKUP_EMPTY_SENTENCE, BACKUP_STATIC_HINT);
      backupRunsCount.textContent = '0 backup runs';
      return;
    }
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
  }

  function loadDetails(name) {
    if (state.instance !== name) return Promise.resolve();
    var dbUrl = '/console/api/cloudsql/databases?instance=' + encodeURIComponent(name);
    var brUrl = '/console/api/cloudsql/backup-runs?instance=' + encodeURIComponent(name);
    if (!hasRows(databasesTbody)) gcp.listLoading(databasesTbody);
    if (!hasRows(backupTbody)) gcp.listLoading(backupTbody);
    return Promise.all([
      gcp.getJSON(dbUrl).then(function (data) {
        renderDatabases((data && Array.isArray(data.databases)) ? data.databases : []);
      }, function (e) {
        gcp.listError(databasesTbody, dbUrl, e.message);
      }),
      gcp.getJSON(brUrl).then(function (data) {
        renderBackupRuns((data && Array.isArray(data.backupRuns)) ? data.backupRuns : []);
      }, function (e) {
        gcp.listError(backupTbody, brUrl, e.message);
      }),
    ]);
  }

  function selectInstance(name) {
    state.instance = name;
    setActiveRow(name);
    if (detailsStop) detailsStop();
    detailsStop = gcp.poll(function () { return loadDetails(name); }, 3000);
  }

  function load() {
    if (!hasRows(tEl)) gcp.listLoading(tEl);
    return gcp.getJSON(INSTANCES_URL).then(function (data) {
      var instances = (data && Array.isArray(data.instances)) ? data.instances : [];
      instancesCount.textContent = instances.length + (instances.length === 1 ? ' instance' : ' instances');
      if (instances.length === 0) {
        gcp.listEmpty(tEl, INSTANCES_SENTENCE, INSTANCES_HINT);
      } else {
        tEl.innerHTML = '';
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
      }
      var names = instances.map(function (i) { return i.name; });
      if (state.instance && names.indexOf(state.instance) < 0) {
        state.instance = '';
        if (detailsStop) { detailsStop(); detailsStop = null; }
        staticGated();
      }
    }).catch(function (e) {
      gcp.listError(tEl, INSTANCES_URL, e.message);
    });
  }

  gcp.poll(load, 3000);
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

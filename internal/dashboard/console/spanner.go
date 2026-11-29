package console

import (
	"html/template"
	"net/http"
	"strings"
)

const (
	spannerPageID = "spanner"
	tablesKey     = "tables"
	databaseKey   = "database"
)

const spannerPageJS = `
window.__page = function () {
  var dbEl = document.getElementById('databases');
  var emptyEl = document.getElementById('empty-note');
  var tablesEl = document.getElementById('tables');
  var ddlEl = document.getElementById('ddl');
  var sessEl = document.getElementById('sessions');
  var detailTitle = document.getElementById('detail-title');
  var projectEl = document.getElementById('project');
  var surfaceEl = document.getElementById('surface');
  var state = { database: '' };

  function setActive(ul, key) {
    Array.prototype.forEach.call(ul.children, function (li) {
      li.classList.toggle('active', li.dataset.key === key);
    });
  }
  function loadStatus() {
    return gcp.getJSON('/console/api/spanner/status').then(function (data) {
      projectEl.textContent = data.project || '';
      surfaceEl.textContent = data.surface || '';
    });
  }
  function loadDatabases() {
    return gcp.getJSON('/console/api/spanner/databases').then(function (data) {
      var dbs = data.databases || [];
      emptyEl.hidden = dbs.length > 0;
      dbEl.innerHTML = '';
      dbs.forEach(function (db) {
        var li = gcp.el('li', { 'data-key': db.name, text: db.id });
        li.appendChild(gcp.el('small', { text: (db.tables || 0) + ' tables · ' + (db.ddlStatements || 0) + ' ddl' }));
        li.style.cursor = 'pointer';
        li.addEventListener('click', function () {
          state.database = db.name;
          setActive(dbEl, db.name);
          detailTitle.textContent = 'Database · ' + db.id;
          loadDetail();
        });
        dbEl.appendChild(li);
      });
      if (state.database && !dbs.some(function (d) { return d.name === state.database; })) {
        state.database = '';
        detailTitle.textContent = 'Database';
        tablesEl.innerHTML = '';
        ddlEl.innerHTML = '';
      }
    });
  }
  function loadDetail() {
    if (!state.database) return Promise.resolve();
    return Promise.all([
      gcp.getJSON('/console/api/spanner/tables?database=' + encodeURIComponent(state.database)),
      gcp.getJSON('/console/api/spanner/ddl?database=' + encodeURIComponent(state.database)),
    ]).then(function (results) {
      tablesEl.innerHTML = '';
      (results[0].tables || []).forEach(function (t) {
        tablesEl.appendChild(gcp.el('tr', null, [
          gcp.el('td', { text: t.name }),
          gcp.el('td', { text: String(t.rows) }),
        ]));
      });
      ddlEl.innerHTML = '';
      (results[1].statements || []).forEach(function (stmt) {
        ddlEl.appendChild(gcp.el('li', { text: stmt }));
      });
    });
  }
  function loadSessions() {
    return gcp.getJSON('/console/api/spanner/sessions').then(function (data) {
      sessEl.innerHTML = '';
      (data.sessions || []).forEach(function (s) {
        sessEl.appendChild(gcp.el('tr', null, [
          gcp.el('td', { text: s.name }),
          gcp.el('td', { text: s.database || '' }),
          gcp.el('td', { text: s.multiplexed ? 'yes' : 'no' }),
          gcp.el('td', { text: s.created || '' }),
          gcp.el('td', { text: s.lastUsed || '' }),
        ]));
      });
    });
  }
  gcp.poll(function () {
    return Promise.all([loadStatus(), loadDatabases()]).then(function () {
      setActive(dbEl, state.database);
      return Promise.all([loadDetail(), loadSessions()]);
    });
  }, 2000);
};
`

func (s *Service) pageSpanner(w http.ResponseWriter, _ *http.Request) {
	s.render(w, "spanner.html", "Spanner", spannerPageID, map[string]any{
		pageScriptKey: template.JS(spannerPageJS),
	})
}

func (s *Service) apiSpanner(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/console/api/"+spannerPageID+"/")
	switch rest {
	case "status":
		writeJSON(w, http.StatusOK, s.opts.Spanner.ConsoleStatus())
	case "databases":
		dbs, err := s.opts.Spanner.ConsoleDatabases()
		if err != nil {
			adapterWriteErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"databases": dbs})
	case tablesKey:
		database := r.URL.Query().Get(databaseKey)
		if database == "" {
			writeErr(w, http.StatusBadRequest, databaseKey+" required")
			return
		}
		rows, err := s.opts.Spanner.ConsoleTables(database)
		if err != nil {
			adapterWriteErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{databaseKey: database, tablesKey: rows})
	case "ddl":
		database := r.URL.Query().Get(databaseKey)
		if database == "" {
			writeErr(w, http.StatusBadRequest, databaseKey+" required")
			return
		}
		stmts, err := s.opts.Spanner.ConsoleDDLLog(database)
		if err != nil {
			adapterWriteErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{databaseKey: database, "statements": stmts})
	case "sessions":
		sessions, err := s.opts.Spanner.ConsoleSessions()
		if err != nil {
			adapterWriteErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"sessions": sessions})
	default:
		http.NotFound(w, r)
	}
}

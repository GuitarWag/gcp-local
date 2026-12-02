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
  var dbsEl = document.getElementById('databases');
  var emptyEl = document.getElementById('empty-note');
  var dbsCountEl = document.getElementById('dbs-count');
  var detailHead = document.getElementById('detail-head');
  var tablesEl = document.getElementById('tables');
  var tablesCountEl = document.getElementById('tables-count');
  var ddlEl = document.getElementById('ddl');
  var ddlCountEl = document.getElementById('ddl-count');
  var sessEl = document.getElementById('sessions');
  var sessCountEl = document.getElementById('sessions-count');
  var projectEl = document.getElementById('project');
  var surfaceEl = document.getElementById('surface');
  var state = { database: '' };
  var dbsByName = {};

  function leaf(name) {
    var i = name.lastIndexOf('/');
    return i >= 0 ? name.slice(i + 1) : name;
  }
  function countLabel(n, one, many) { return n + ' ' + (n === 1 ? one : many); }
  function setCount(el, n, one, many) { el.textContent = countLabel(n, one, many); }
  function setActive(ul, name) {
    Array.prototype.forEach.call(ul.children, function (li) {
      li.classList.toggle('active', li.dataset.name === name);
    });
  }
  function renderDetailHead() {
    detailHead.innerHTML = '';
    if (!state.database) return;
    var db = dbsByName[state.database];
    if (!db) return;
    var nav = gcp.breadcrumb('Databases', db.id);
    nav.style.margin = '0';
    detailHead.appendChild(nav);
    detailHead.appendChild(gcp.copyButton(db.name));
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
      setCount(dbsCountEl, dbs.length, 'database', 'databases');
      dbsEl.innerHTML = '';
      dbsByName = {};
      dbs.forEach(function (db) {
        dbsByName[db.name] = db;
        var row = gcp.listRow(db.id,
          countLabel(db.tables || 0, 'table', 'tables') + ' · ' + countLabel(db.ddlStatements || 0, 'ddl statement', 'ddl statements'), {
          full: db.name,
          active: state.database === db.name,
          chevron: true,
        });
        row.dataset.name = db.name;
        row.addEventListener('click', function () {
          state.database = db.name;
          setActive(dbsEl, db.name);
          renderDetailHead();
          loadDetail();
        });
        dbsEl.appendChild(row);
      });
      if (state.database && !dbsByName[state.database]) {
        state.database = '';
        detailHead.innerHTML = '';
        tablesEl.innerHTML = '';
        ddlEl.innerHTML = '';
        setCount(tablesCountEl, 0, 'table', 'tables');
        setCount(ddlCountEl, 0, 'statement', 'statements');
      }
      renderDetailHead();
    });
  }
  function loadDetail() {
    if (!state.database) return Promise.resolve();
    return Promise.all([
      gcp.getJSON('/console/api/spanner/tables?database=' + encodeURIComponent(state.database)),
      gcp.getJSON('/console/api/spanner/ddl?database=' + encodeURIComponent(state.database)),
    ]).then(function (results) {
      var tables = results[0].tables || [];
      var stmts = results[1].statements || [];
      setCount(tablesCountEl, tables.length, 'table', 'tables');
      tablesEl.innerHTML = '';
      tables.forEach(function (t) {
        tablesEl.appendChild(gcp.listRow(t.name, countLabel(t.rows, 'row', 'rows'), { full: t.name }));
      });
      setCount(ddlCountEl, stmts.length, 'statement', 'statements');
      ddlEl.innerHTML = '';
      stmts.forEach(function (stmt) {
        ddlEl.appendChild(gcp.listRow(stmt, '', { full: stmt }));
      });
    });
  }
  function loadSessions() {
    return gcp.getJSON('/console/api/spanner/sessions').then(function (data) {
      var sessions = data.sessions || [];
      setCount(sessCountEl, sessions.length, 'session', 'sessions');
      sessEl.innerHTML = '';
      sessions.forEach(function (s) {
        var meta = [];
        if (s.database) meta.push(leaf(s.database));
        if (s.multiplexed) meta.push('multiplexed');
        var row = gcp.listRow(leaf(s.name), meta.join(' · '), { full: s.name });
        var timeSpan = gcp.time(s.lastUsed, { relative: true });
        timeSpan.className = 'list-row-meta';
        row.querySelector('.list-row-body').appendChild(timeSpan);
        sessEl.appendChild(row);
      });
    });
  }
  gcp.poll(function () {
    return Promise.all([loadStatus(), loadDatabases()]).then(function () {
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

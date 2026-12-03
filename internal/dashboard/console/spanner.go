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

const spannerPageJS = `window.__page = function () {
  var dbsEl = document.getElementById('databases');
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
  var tablesCmd = '<code>gcloud spanner databases ddl update &lt;database&gt; --instance &lt;instance&gt; --ddl=\'CREATE TABLE …\'</code>';

  function showsRows(el) {
    for (var i = 0; i < el.children.length; i++) {
      if (!el.children[i].classList.contains('list-state')) return true;
    }
    return false;
  }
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
    var url = '/console/api/spanner/databases';
    if (!showsRows(dbsEl)) gcp.listLoading(dbsEl);
    return gcp.getJSON(url).then(function (data) {
      var dbs = data.databases || [];
      dbsByName = {};
      setCount(dbsCountEl, dbs.length, 'database', 'databases');
      if (dbs.length === 0) {
        gcp.listEmpty(dbsEl, 'No databases yet.', '<code>gcloud spanner databases create &lt;database&gt; --instance &lt;instance&gt;</code>');
      } else {
        dbsEl.innerHTML = '';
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
            gcp.listLoading(tablesEl);
            gcp.listLoading(ddlEl);
            loadDetail();
          });
          dbsEl.appendChild(row);
        });
      }
      if (state.database && !dbsByName[state.database]) {
        state.database = '';
        detailHead.innerHTML = '';
        gcp.listEmpty(tablesEl, 'Select a database to see its tables.', tablesCmd);
        gcp.listEmpty(ddlEl, 'Select a database to see recorded DDL.', tablesCmd);
        setCount(tablesCountEl, 0, 'table', 'tables');
        setCount(ddlCountEl, 0, 'statement', 'statements');
      }
      renderDetailHead();
    }).catch(function (e) {
      gcp.listError(dbsEl, url, e.message);
    });
  }
  function loadDetail() {
    if (!state.database) return Promise.resolve();
    var tablesURL = '/console/api/spanner/tables?database=' + encodeURIComponent(state.database);
    var ddlURL = '/console/api/spanner/ddl?database=' + encodeURIComponent(state.database);
    if (!showsRows(tablesEl)) gcp.listLoading(tablesEl);
    if (!showsRows(ddlEl)) gcp.listLoading(ddlEl);
    var tablesReq = gcp.getJSON(tablesURL).then(function (t) {
      var rows = t.tables || [];
      setCount(tablesCountEl, rows.length, 'table', 'tables');
      if (rows.length === 0) {
        gcp.listEmpty(tablesEl, 'No tables yet.', tablesCmd);
        return;
      }
      tablesEl.innerHTML = '';
      rows.forEach(function (tb) {
        tablesEl.appendChild(gcp.listRow(tb.name, countLabel(tb.rows, 'row', 'rows'), { full: tb.name }));
      });
    }).catch(function (e) { gcp.listError(tablesEl, tablesURL, e.message); });
    var ddlReq = gcp.getJSON(ddlURL).then(function (d) {
      var stmts = d.statements || [];
      setCount(ddlCountEl, stmts.length, 'statement', 'statements');
      if (stmts.length === 0) {
        gcp.listEmpty(ddlEl, 'No recorded DDL yet.', tablesCmd);
        return;
      }
      ddlEl.innerHTML = '';
      stmts.forEach(function (stmt, i) {
        var row = gcp.listRow('Statement ' + (i + 1), '', { full: stmt });
        row.querySelector('.list-row-body').appendChild(gcp.el('div', { class: 'code', html: gcp.code(stmt) }));
        ddlEl.appendChild(row);
      });
    }).catch(function (e) { gcp.listError(ddlEl, ddlURL, e.message); });
    return Promise.all([tablesReq, ddlReq]);
  }
  function loadSessions() {
    var url = '/console/api/spanner/sessions';
    if (!showsRows(sessEl)) gcp.listLoading(sessEl);
    return gcp.getJSON(url).then(function (data) {
      var sessions = data.sessions || [];
      setCount(sessCountEl, sessions.length, 'session', 'sessions');
      if (sessions.length === 0) {
        gcp.listEmpty(sessEl, 'No sessions yet.', 'Open one with the <code>Cloud Spanner</code> SDK.');
        return;
      }
      sessEl.innerHTML = '';
      sessions.forEach(function (s) {
        var meta = [];
        if (s.database) meta.push(leaf(s.database));
        if (s.multiplexed) meta.push('multiplexed');
        if (s.lastUsed) meta.push(gcp.time(s.lastUsed, { relative: true }).textContent);
        sessEl.appendChild(gcp.listRow(leaf(s.name), meta.join(' · '), { full: s.name }));
      });
    }).catch(function (e) {
      gcp.listError(sessEl, url, e.message);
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

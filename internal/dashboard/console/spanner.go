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
  var tablesEl = document.getElementById('tables');
  var ddlEl = document.getElementById('ddl');
  var sessEl = document.getElementById('sessions');
  var detailTitle = document.getElementById('detail-title');
  var projectEl = document.getElementById('project');
  var surfaceEl = document.getElementById('surface');
  var state = { database: '' };

  var preTablesHTML = tablesEl.innerHTML;
  var preDDLHTML = ddlEl.innerHTML;

  function showsRows(el) {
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
  function loadStatus() {
    return gcp.getJSON('/console/api/spanner/status').then(function (data) {
      projectEl.textContent = data.project || '';
      surfaceEl.textContent = data.surface || '';
    });
  }
  function loadDatabases() {
    var url = '/console/api/spanner/databases';
    if (!showsRows(dbEl)) gcp.listLoading(dbEl);
    return gcp.getJSON(url).then(function (data) {
      var dbs = data.databases || [];
      dbEl.innerHTML = '';
      if (dbs.length === 0) {
        gcp.listEmpty(dbEl, 'No databases yet.', '<code>gcloud spanner databases create &lt;database&gt; --instance &lt;instance&gt;</code>');
      } else {
        dbs.forEach(function (db) {
          var li = gcp.el('li', { 'data-key': db.name, text: db.id });
          li.appendChild(gcp.el('small', { text: (db.tables || 0) + ' tables · ' + (db.ddlStatements || 0) + ' ddl' }));
          li.style.cursor = 'pointer';
          li.addEventListener('click', function () {
            state.database = db.name;
            setActive(dbEl, db.name);
            detailTitle.textContent = 'Database · ' + db.id;
            gcp.listLoading(tablesEl);
            gcp.listLoading(ddlEl);
            loadDetail();
          });
          dbEl.appendChild(li);
        });
      }
      if (state.database && !dbs.some(function (d) { return d.name === state.database; })) {
        state.database = '';
        detailTitle.textContent = 'Database';
        tablesEl.innerHTML = preTablesHTML;
        ddlEl.innerHTML = preDDLHTML;
      }
    }).catch(function (e) {
      gcp.listError(dbEl, url, e.message);
    });
  }
  function loadDetail() {
    if (!state.database) return Promise.resolve();
    var tablesURL = '/console/api/spanner/tables?database=' + encodeURIComponent(state.database);
    var ddlURL = '/console/api/spanner/ddl?database=' + encodeURIComponent(state.database);
    var tablesCmd = '<code>gcloud spanner databases ddl update &lt;database&gt; --instance &lt;instance&gt; --ddl=\'CREATE TABLE …\'</code>';
    if (!showsRows(tablesEl)) gcp.listLoading(tablesEl);
    if (!showsRows(ddlEl)) gcp.listLoading(ddlEl);
    return Promise.all([
      gcp.getJSON(tablesURL).then(function (t) {
        var rows = t.tables || [];
        tablesEl.innerHTML = '';
        if (rows.length === 0) {
          gcp.listEmpty(tablesEl, 'No tables yet.', tablesCmd);
          return;
        }
        rows.forEach(function (tb) {
          tablesEl.appendChild(gcp.el('tr', null, [
            gcp.el('td', { text: tb.name }),
            gcp.el('td', { text: String(tb.rows) }),
          ]));
        });
      }).catch(function (e) { gcp.listError(tablesEl, tablesURL, e.message); }),
      gcp.getJSON(ddlURL).then(function (d) {
        var stmts = d.statements || [];
        ddlEl.innerHTML = '';
        if (stmts.length === 0) {
          gcp.listEmpty(ddlEl, 'No recorded DDL yet.', tablesCmd);
          return;
        }
        stmts.forEach(function (stmt) {
          ddlEl.appendChild(gcp.el('li', { text: stmt }));
        });
      }).catch(function (e) { gcp.listError(ddlEl, ddlURL, e.message); }),
    ]);
  }
  function loadSessions() {
    var url = '/console/api/spanner/sessions';
    if (!showsRows(sessEl)) gcp.listLoading(sessEl);
    return gcp.getJSON(url).then(function (data) {
      var sessions = data.sessions || [];
      sessEl.innerHTML = '';
      if (sessions.length === 0) {
        gcp.listEmpty(sessEl, 'No sessions yet.', 'Open one with the <code>Cloud Spanner</code> SDK.');
        return;
      }
      sessions.forEach(function (s) {
        sessEl.appendChild(gcp.el('tr', null, [
          gcp.el('td', { text: s.name }),
          gcp.el('td', { text: s.database || '' }),
          gcp.el('td', { text: s.multiplexed ? 'yes' : 'no' }),
          gcp.el('td', { text: s.created || '' }),
          gcp.el('td', { text: s.lastUsed || '' }),
        ]));
      });
    }).catch(function (e) {
      gcp.listError(sessEl, url, e.message);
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

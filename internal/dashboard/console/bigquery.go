package console

import (
	"encoding/json"
	"html/template"
	"net/http"
	"strings"
)

const bigqueryPageJS = `
window.__page = function () {
  var dsEl = document.getElementById('datasets');
  var tblEl = document.getElementById('tables');
  var qInput = document.getElementById('query');
  var qBtn = document.getElementById('run');
  var qOut = document.getElementById('result');
  var datasetsCount = document.getElementById('datasets-count');
  var tablesCount = document.getElementById('tables-count');
  var queryCount = document.getElementById('query-count');
  var state = { dataset: '' };

  function hasItemRows(el) {
    if (!el) return false;
    for (var i = 0; i < el.children.length; i++) {
      if (!el.children[i].classList.contains('list-state')) return true;
    }
    return false;
  }

  function setActive(ul, name) {
    Array.prototype.forEach.call(ul.children, function (li) {
      li.classList.toggle('active', li.dataset.name === name);
    });
  }
  function loadDatasets() {
    var url = '/console/api/bigquery/datasets';
    if (!hasItemRows(dsEl)) gcp.listLoading(dsEl);
    return gcp.getJSON(url).then(function (data) {
      var datasets = data.datasets || [];
      if (datasets.length === 0) {
        gcp.listEmpty(dsEl, 'No datasets yet.', '<code>bq mk &lt;dataset&gt;</code>');
        datasetsCount.textContent = datasets.length + (datasets.length === 1 ? ' dataset' : ' datasets');
        return;
      }
      dsEl.innerHTML = '';
      datasets.forEach(function (d) {
        var meta = d.creationTime ? gcp.time(d.creationTime).textContent : '';
        var row = gcp.listRow(d.id, meta, { chevron: true, active: d.id === state.dataset });
        row.setAttribute('data-name', d.id);
        row.addEventListener('click', function () { state.dataset = d.id; setActive(dsEl, d.id); loadTables(); });
        dsEl.appendChild(row);
      });
      datasetsCount.textContent = datasets.length + (datasets.length === 1 ? ' dataset' : ' datasets');
    }).catch(function (e) {
      gcp.listError(dsEl, url, e.message);
    });
  }
  function loadTables() {
    if (!state.dataset) {
      tblEl.innerHTML = '';
      tablesCount.textContent = '0 tables';
      return;
    }
    var url = '/console/api/bigquery/tables?dataset=' + encodeURIComponent(state.dataset);
    if (!hasItemRows(tblEl)) gcp.listLoading(tblEl);
    return gcp.getJSON(url).then(function (data) {
      var tables = data.tables || [];
      if (tables.length === 0) {
        gcp.listEmpty(tblEl, 'No tables yet.', '<code>bq mk --table &lt;dataset&gt;.&lt;table&gt;</code>');
        tablesCount.textContent = tables.length + (tables.length === 1 ? ' table' : ' tables');
        return;
      }
      tblEl.innerHTML = '';
      tables.forEach(function (t) {
        var created = gcp.el('td');
        if (t.creationTime) created.appendChild(gcp.time(t.creationTime));
        else created.textContent = '-';
        tblEl.appendChild(gcp.el('tr', null, [
          gcp.el('td', { html: gcp.code(t.id || '') }),
          gcp.el('td', { text: String(t.fields || 0), class: 'num' }),
          gcp.el('td', { text: String(t.rows || 0), class: 'num' }),
          created,
        ]));
      });
      tablesCount.textContent = tables.length + (tables.length === 1 ? ' table' : ' tables');
    }).catch(function (e) {
      gcp.listError(tblEl, url, e.message);
    });
  }
  qBtn.addEventListener('click', function () {
    var q = qInput.value.trim();
    if (!q) return;
    gcp.postJSON('/console/api/bigquery/query', { query: q }).then(function (data) {
      var rows = data.rows || [];
      var cols = data.columns || [];
      queryCount.textContent = rows.length + (rows.length === 1 ? ' row' : ' rows');
      qOut.innerHTML = '';
      if (rows.length === 0) {
        qOut.appendChild(gcp.el('p', { class: 'empty', text: 'no rows' }));
        return;
      }
      var tbl = gcp.el('table', { class: 'compact' });
      tbl.appendChild(gcp.el('thead', null, [
        gcp.el('tr', null, cols.map(function (c) { return gcp.el('th', { text: String(c) }); })),
      ]));
      var tb = gcp.el('tbody');
      rows.forEach(function (r) {
        tb.appendChild(gcp.el('tr', null, cols.map(function (c) {
          var td = gcp.el('td');
          if (r[c] == null) td.textContent = '';
          else td.innerHTML = gcp.code(String(r[c]));
          return td;
        })));
      });
      tbl.appendChild(tb);
      qOut.appendChild(tbl);
    }).catch(function (e) {
      queryCount.textContent = '';
      qOut.innerHTML = '';
      qOut.appendChild(gcp.el('p', { class: 'empty', text: 'error: ' + e.message }));
    });
  });
  loadDatasets();
};
`

func (s *Service) pageBigQuery(w http.ResponseWriter, _ *http.Request) {
	s.render(w, "bigquery.html", "BigQuery", "bigquery", map[string]any{
		"PageScript": template.JS(bigqueryPageJS),
	})
}

type bqQuery struct {
	Query string `json:"query"`
}

func (s *Service) apiBigQuery(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/console/api/bigquery/")
	switch rest {
	case "datasets":
		ds, err := s.opts.BigQuery.ConsoleDatasets()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"datasets": ds})
	case "tables":
		dataset := r.URL.Query().Get("dataset")
		if dataset == "" {
			writeErr(w, http.StatusBadRequest, "dataset required")
			return
		}
		tables, err := s.opts.BigQuery.ConsoleTables(dataset)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"tables": tables})
	case "query":
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, "POST required")
			return
		}
		var req bqQuery
		_ = json.NewDecoder(r.Body).Decode(&req)
		if strings.TrimSpace(req.Query) == "" {
			writeErr(w, http.StatusBadRequest, "query required")
			return
		}
		result, err := s.opts.BigQuery.ConsoleQuery(req.Query)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, result)
	default:
		http.NotFound(w, r)
	}
}

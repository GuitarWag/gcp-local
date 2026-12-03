package console

import (
	"bytes"
	"encoding/json"
	"html/template"
	"net/http"
	"strconv"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const bigtablePageJS = `
window.__page = function () {
  var tblUl = document.getElementById('tables');
  var tnameEl = document.getElementById('tname');
  var famTbl = document.getElementById('families');
  var rowsTbl = document.getElementById('rows');
  var detailEl = document.getElementById('rowdetail');
  var detailHead = document.getElementById('rowdetail-head');
  var state = { table: '', row: '' };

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

  function resetRowDetail() {
    detailEl.innerHTML = '';
    detailHead.textContent = 'Row detail';
  }

  function resetGatedContainers() {
    tnameEl.textContent = 'Select a table.';
    gcp.listEmpty(famTbl, 'Select a table to see its families.', 'Define one with the <code>Bigtable</code> API.');
    gcp.listEmpty(rowsTbl, 'Select a table to see its rows.', 'Insert one with the <code>Bigtable</code> API.');
    resetRowDetail();
  }

  function renderFamilies(tables) {
    var t = tables.filter(function (x) { return x.name === state.table; })[0];
    var fams = (t && t.families) || [];
    if (!t) {
      gcp.listEmpty(famTbl, 'Select a table to see its families.', 'Define one with the <code>Bigtable</code> API.');
      return;
    }
    if (fams.length === 0) {
      gcp.listEmpty(famTbl, 'No families yet.', 'Define one with the <code>Bigtable</code> API.');
      return;
    }
    famTbl.innerHTML = '';
    fams.forEach(function (f) {
      famTbl.appendChild(gcp.el('tr', null, [
        gcp.el('td', { text: f.name }),
        gcp.el('td', { text: String(f.order), class: 'num' }),
        gcp.el('td', { text: f.gcRule || '', class: 'muted' }),
        gcp.el('td', { text: f.valueType || '', class: 'muted' }),
      ]));
    });
  }

  function loadTables() {
    var url = '/console/api/bigtable/tables';
    if (!hasItemRows(tblUl)) gcp.listLoading(tblUl);
    return gcp.getJSON(url).then(function (data) {
      var tables = data.tables || [];
      if (tables.length === 0) {
        gcp.listEmpty(tblUl, 'No tables yet.', '<code>gcloud bigtable tables create &lt;table&gt; --instance &lt;instance&gt; --column-families &lt;families&gt;</code>');
        state.table = '';
        state.row = '';
        resetGatedContainers();
        return;
      }
      if (!state.table || !tables.some(function (t) { return t.name === state.table; })) {
        state.table = tables[0].name;
        state.row = '';
      }
      tblUl.innerHTML = '';
      tables.forEach(function (t) {
        var li = gcp.el('li', { 'data-name': t.name }, [
          gcp.el('span', { text: t.name }),
          gcp.el('small', { text: (t.families || []).length + ' fam · ' + String(t.rows || 0) + ' rows' }),
        ]);
        li.addEventListener('click', function () {
          state.table = t.name;
          state.row = '';
          setActive(tblUl, t.name);
          renderFamilies(tables);
          loadRows();
        });
        tblUl.appendChild(li);
      });
      setActive(tblUl, state.table);
      renderFamilies(tables);
      return loadRows();
    }).catch(function (e) {
      gcp.listError(tblUl, url, e.message);
    });
  }

  function fmtSize(n) {
    if (n == null) return '';
    if (n < 1024) return n + ' B';
    if (n < 1048576) return (n / 1024).toFixed(1) + ' KiB';
    return (n / 1048576).toFixed(1) + ' MiB';
  }

  function loadRows() {
    tnameEl.textContent = state.table || 'Select a table.';
    if (!state.table) return;
    var url = '/console/api/bigtable/rows?table=' + encodeURIComponent(state.table);
    if (!hasItemRows(rowsTbl)) gcp.listLoading(rowsTbl);
    return gcp.getJSON(url).then(function (data) {
      var rows = data.rows || [];
      if (rows.length === 0) {
        gcp.listEmpty(rowsTbl, 'No rows yet.', 'Insert one with the <code>Bigtable</code> API.');
        if (state.row) { state.row = ''; resetRowDetail(); }
        return;
      }
      rowsTbl.innerHTML = '';
      rows.forEach(function (r) {
        var tr = gcp.el('tr', { 'data-key': r.key }, [
          gcp.el('td', { text: r.key, class: 'muted' }),
          gcp.el('td', { text: String(r.cellCount || 0), class: 'num' }),
          gcp.el('td', { text: fmtSize(r.size), class: 'num' }),
        ]);
        tr.addEventListener('click', function () {
          state.row = r.key;
          showRowDetail(r);
        });
        rowsTbl.appendChild(tr);
      });
      if (state.row) {
        var sel = rows.filter(function (r) { return r.key === state.row; })[0];
        if (sel) showRowDetail(sel);
        else { state.row = ''; resetRowDetail(); }
      } else {
        resetRowDetail();
      }
    }).catch(function (e) {
      gcp.listError(rowsTbl, url, e.message);
    });
  }

  function showRowDetail(r) {
    setActive(rowsTbl, r.key);
    detailHead.textContent = 'Row detail — ' + r.key;
    detailEl.innerHTML = '';
    (r.families || []).forEach(function (f) {
      detailEl.appendChild(gcp.el('h4', { text: f.name }));
      var tbl = gcp.el('table', { class: 'compact' });
      tbl.appendChild(gcp.el('thead', null, [gcp.el('tr', null, [
        gcp.el('th', { text: 'Qualifier' }),
        gcp.el('th', { text: 'Timestamp (µs)' }),
        gcp.el('th', { text: 'Size' }),
        gcp.el('th', { text: 'Value' }),
      ])]));
      var body = gcp.el('tbody');
      (f.cells || []).forEach(function (c) {
        var valTd = c.value != null ? gcp.el('td', { text: String(c.value), class: 'muted' })
                                    : gcp.el('td', { text: fmtSize(c.size), class: 'num' });
        body.appendChild(gcp.el('tr', null, [
          gcp.el('td', { text: c.qualifier || '', class: 'muted' }),
          gcp.el('td', { text: String(c.ts || 0), class: 'num' }),
          gcp.el('td', { text: fmtSize(c.size), class: 'num' }),
          valTd,
        ]));
      });
      tbl.appendChild(body);
      detailEl.appendChild(tbl);
    });
  }

  gcp.poll(loadTables, 3000);
};
`

const (
	bigtableID       = "bigtable"
	bigtableRowKey   = "rows"
	bigtableTableKey = "tables"
)

// pageScriptKey is the render-data key every page uses for its inline JS.
const pageScriptKey = "PageScript"

func (s *Service) pageBigtable(w http.ResponseWriter, _ *http.Request) {
	bootstrap := s.bigtableBootstrap()
	s.render(w, "bigtable.html", "Bigtable", bigtableID, map[string]any{
		pageScriptKey:   template.JS(bigtablePageJS),
		"BootstrapJSON": template.JS(bootstrap),
	})
}

// bigtableBootstrap server-renders the first table's rows into the page so
// the HTML body carries the seeded data. Console errors degrade to whatever
// was fetched; a failed marshal embeds nothing.
func (s *Service) bigtableBootstrap() string {
	tables, err := s.opts.Bigtable.ConsoleTables()
	if err != nil || len(tables) == 0 {
		return ""
	}
	name, _ := tables[0]["name"].(string)
	if name == "" {
		return ""
	}
	rows, err := s.opts.Bigtable.ConsoleRows(name, 100)
	if err != nil {
		rows = []map[string]any{}
	}
	raw, err := json.Marshal(map[string]any{bigtableTableKey: tables, bigtableRowKey: rows})
	if err != nil {
		return ""
	}
	// Escape HTML delimiters so a value with </script> cannot close the tag.
	raw = bytes.ReplaceAll(raw, []byte("&"), []byte("\\u0026"))
	raw = bytes.ReplaceAll(raw, []byte("<"), []byte("\\u003c"))
	raw = bytes.ReplaceAll(raw, []byte(">"), []byte("\\u003e"))
	return string(raw)
}

func (s *Service) apiBigtable(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/console/api/bigtable/")
	switch rest {
	case "status":
		writeJSON(w, http.StatusOK, s.opts.Bigtable.ConsoleStatus())
	case bigtableTableKey:
		tables, err := s.opts.Bigtable.ConsoleTables()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{bigtableTableKey: tables})
	case bigtableRowKey:
		table := r.URL.Query().Get("table")
		if table == "" {
			writeErr(w, http.StatusBadRequest, "table required")
			return
		}
		limit := 0
		if raw := r.URL.Query().Get("limit"); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n <= 0 {
				writeErr(w, http.StatusBadRequest, "limit must be a positive integer")
				return
			}
			limit = n
		}
		rows, err := s.opts.Bigtable.ConsoleRows(table, limit)
		if err != nil {
			if status.Code(err) == codes.NotFound {
				writeErr(w, http.StatusNotFound, err.Error())
			} else {
				writeErr(w, http.StatusInternalServerError, err.Error())
			}
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"table": table, bigtableRowKey: rows})
	default:
		http.NotFound(w, r)
	}
}

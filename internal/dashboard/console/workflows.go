package console

import (
	"errors"
	"html/template"
	"net/http"
	"strconv"
	"strings"
)

const (
	workflowsPageID = "workflows"
	workflowNameKey = "name"
)

const workflowsPageJS = `
window.__page = function () {
  var listEl = document.getElementById('workflows');
  var countEl = document.getElementById('result-count');
  var panelHead = document.getElementById('panel-head');
  var detailStateEl = document.getElementById('detail-state');
  var detailRevisionEl = document.getElementById('detail-revision');
  var detailCallLogEl = document.getElementById('detail-calllog');
  var detailCreatedEl = document.getElementById('detail-created');
  var detailUpdatedEl = document.getElementById('detail-updated');
  var detailDescriptionEl = document.getElementById('detail-description');
  var sourceEl = document.getElementById('source');
  var labelsEl = document.getElementById('labels');
  var execListEl = document.getElementById('executions');
  var execDetailEl = document.getElementById('execution-detail');
  var errorEl = document.getElementById('detail-error');
  var deleteBtn = document.getElementById('delete-btn');
  var workflowsURL = '/console/api/workflows/workflows';
  var state = { name: '', id: '', execSelected: '' };

  var outcomeEl = gcp.el('div', { style: 'font-size:12.5px; padding:6px 8px; border-radius:6px; margin:8px 0;' });
  outcomeEl.hidden = true;
  deleteBtn.parentNode.insertBefore(outcomeEl, deleteBtn.nextSibling);
  function showOutcome(msg, kind) {
    outcomeEl.style.color = kind === 'error' ? '#d93025' : '#1e8e3e';
    outcomeEl.style.background = kind === 'error' ? '#fce8e6' : '#e6f4ea';
    outcomeEl.textContent = msg;
    outcomeEl.hidden = false;
  }
  function clearOutcome() {
    outcomeEl.hidden = true;
    outcomeEl.textContent = '';
  }

  function showingItems(el) {
    for (var i = 0; i < el.children.length; i++) {
      if (!el.children[i].classList.contains('list-state')) return true;
    }
    return false;
  }
  function workflowURL(name) {
    return '/console/api/workflows/workflow?name=' + encodeURIComponent(name);
  }
  function setActive(ul, key) {
    Array.prototype.forEach.call(ul.children, function (li) {
      li.classList.toggle('active', li.dataset.key === key);
    });
  }
  function showError(msg) {
    errorEl.hidden = false;
    errorEl.textContent = msg;
  }
  function clearError() {
    errorEl.hidden = true;
    errorEl.textContent = '';
  }
  function errorMessage(text) {
    try {
      var body = JSON.parse(text);
      if (body && body.error && body.error.message) return body.error.message;
    } catch (e) { /* not JSON */ }
    return text || 'request failed';
  }
  function statePill(stateName) {
    return gcp.el('span', { class: stateName === 'ACTIVE' ? 'pill ok' : 'pill muted', text: stateName || 'UNKNOWN' });
  }
  function executionPill(stateName) {
    var cls = 'pill muted';
    if (stateName === 'SUCCEEDED') cls = 'pill ok';
    else if (stateName === 'FAILED') cls = 'pill error';
    else if (stateName === 'CANCELLED') cls = 'pill muted';
    else if (stateName === 'ACTIVE') cls = 'pill starting';
    return gcp.el('span', { class: cls, text: stateName || 'UNKNOWN' });
  }
  function truncateText(s) {
    var v = cellText(s);
    return v.length > 500 ? v.slice(0, 500) + '...' : v;
  }
  function renderExecutionDetail(row) {
    if (!row) {
      execDetailEl.hidden = true;
      execDetailEl.textContent = '';
      return;
    }
    var msg = '';
    if (row.state === 'SUCCEEDED') {
      msg = truncateText(row.result);
    } else if (row.state === 'FAILED' || row.state === 'CANCELLED') {
      var err = row.error || {};
      msg = truncateText(err.payload);
    } else if (row.state === 'ACTIVE') {
      msg = 'Result and error are not available while the execution is ACTIVE.';
    }
    execDetailEl.hidden = !msg;
    execDetailEl.textContent = msg;
  }
  function cellText(v) { return v == null ? '' : String(v); }
  function shortDescription(v) {
    var s = cellText(v);
    return s.length > 60 ? s.slice(0, 57) + '...' : s;
  }
  function renderCount(n) {
    countEl.textContent = n + ' ' + (n === 1 ? 'workflow' : 'workflows');
  }
  function timeValue(el, value) {
    if (!value) {
      el.textContent = '-';
      return;
    }
    el.innerHTML = '';
    el.appendChild(gcp.time(value, { relative: true }));
  }
  function clearDetail() {
    panelHead.innerHTML = '';
    detailStateEl.innerHTML = '';
    detailRevisionEl.textContent = '-';
    detailCallLogEl.textContent = '-';
    detailCreatedEl.textContent = '-';
    detailUpdatedEl.textContent = '-';
    detailDescriptionEl.textContent = '-';
    sourceEl.textContent = 'Select a workflow to see the full sourceContents.';
    gcp.listEmpty(labelsEl, 'Select a workflow to see its labels.', 'Set one with the <code>Workflows</code> API.');
  }
  function renderDetail(w) {
    panelHead.innerHTML = '';
    var crumb = gcp.breadcrumb('Workflows', w.id || w.name || '');
    var leaf = crumb.querySelector('.breadcrumb-part.current');
    if (leaf) leaf.title = w.name || '';
    panelHead.appendChild(crumb);
    panelHead.appendChild(gcp.copyButton(w.name || ''));

    detailStateEl.innerHTML = '';
    detailStateEl.appendChild(statePill(w.state));
    detailRevisionEl.textContent = cellText(w.revisionId) || '-';
    detailCallLogEl.textContent = cellText(w.callLogLevel) || '-';
    timeValue(detailCreatedEl, w.createTime);
    timeValue(detailUpdatedEl, w.updateTime);
    detailDescriptionEl.textContent = cellText(w.description) || '-';
    sourceEl.textContent = cellText(w.sourceContents) || '(empty)';
    labelsEl.innerHTML = '';
    var labels = w.labels || {};
    var keys = Object.keys(labels);
    if (!keys.length) {
      gcp.listEmpty(labelsEl, 'No labels yet.', 'Set one with the <code>Workflows</code> API.');
    } else {
      keys.forEach(function (k) {
        labelsEl.appendChild(gcp.listRow(k, cellText(labels[k])));
      });
    }
  }
  function renderRow(w) {
    var meta = [];
    if (w.revisionId) meta.push('rev ' + w.revisionId);
    if (w.description) meta.push(shortDescription(w.description));
    if (w.callLogLevel) meta.push(w.callLogLevel);
    var li = gcp.listRow(w.id, meta.join(' · '), { active: state.name === w.name, full: w.name, chevron: true });
    li.dataset.key = w.name;
    var rowDelBtn = gcp.el('button', { class: 'btn-destructive', text: 'delete' });
    rowDelBtn.addEventListener('click', function (ev) { ev.stopPropagation(); });
    var frozenRow = null;
    gcp.confirmStep(rowDelBtn, {
      question: function () {
        frozenRow = { name: w.name, id: w.id };
        return 'Delete workflow ' + w.id + '?';
      },
      onConfirm: function () { return requestDelete(frozenRow.name); },
      onSuccess: function () { return handleDeleteSuccess(frozenRow.name, frozenRow.id); },
      onError: function (e) { showError(e.message); },
    });
    li.appendChild(rowDelBtn);
    li.addEventListener('click', function () {
      state.name = w.name;
      state.id = w.id;
      state.execSelected = '';
      clearOutcome();
      deleteBtn.disabled = false;
      setActive(listEl, state.name);
      loadDetail();
    });
    return li;
  }
  function loadDetail() {
    if (!state.name) { clearDetail(); return Promise.resolve(); }
    if (!showingItems(labelsEl)) gcp.listLoading(labelsEl);
    return gcp.getJSON(workflowURL(state.name)).then(function (w) {
      clearError();
      renderDetail(w);
    }).catch(function (e) {
      showError(e.message);
      gcp.listError(labelsEl, workflowURL(state.name), e.message);
    });
  }
  function loadExecutions() {
    if (!state.name) {
      gcp.listEmpty(execListEl, 'Select a workflow to see its executions.', '<code>gcloud workflows run &lt;workflow&gt;</code>');
      execDetailEl.hidden = true;
      execDetailEl.textContent = '';
      state.execSelected = '';
      return Promise.resolve();
    }
    var execURL = '/console/api/workflows/executions?name=' + encodeURIComponent(state.name) + '&limit=100';
    if (!showingItems(execListEl)) gcp.listLoading(execListEl);
    return gcp.getJSON(execURL).then(function (data) {
      clearError();
      var rows = data.executions || [];
      if (rows.length === 0) {
        gcp.listEmpty(execListEl, 'No executions yet.', '<code>gcloud workflows run &lt;workflow&gt;</code>');
      } else {
        execListEl.innerHTML = '';
        rows.forEach(function (row) {
          var meta = [];
          if (row.startTime) meta.push(row.startTime);
          if (row.endTime) meta.push(row.endTime);
          if (row.duration) meta.push(row.duration);
          var li = gcp.el('li', { 'data-key': row.name }, [
            executionPill(row.state),
            gcp.el('span', { text: row.id || '' }),
          ]);
          if (meta.length) li.appendChild(gcp.el('small', { text: meta.join(' · ') }));
          li.style.cursor = 'pointer';
          li.addEventListener('click', function () {
            state.execSelected = row.name;
            setActive(execListEl, state.execSelected);
            renderExecutionDetail(row);
          });
          execListEl.appendChild(li);
        });
      }
      if (state.execSelected && !rows.some(function (r) { return r.name === state.execSelected; })) {
        state.execSelected = '';
        execDetailEl.hidden = true;
        execDetailEl.textContent = '';
      } else if (state.execSelected) {
        var selected = rows.filter(function (r) { return r.name === state.execSelected; })[0];
        renderExecutionDetail(selected);
      } else {
        execDetailEl.hidden = true;
        execDetailEl.textContent = '';
      }
      setActive(execListEl, state.execSelected);
    }).catch(function (e) {
      showError(e.message);
      gcp.listError(execListEl, execURL, e.message);
    });
  }
  function loadList() {
    var url = workflowsURL;
    if (!showingItems(listEl)) gcp.listLoading(listEl);
    return gcp.getJSON(url).then(function (data) {
      var rows = data.workflows || [];
      renderCount(rows.length);
      if (rows.length === 0) {
        gcp.listEmpty(listEl, 'No workflows yet.', '<code>gcloud workflows deploy &lt;workflow&gt; --source &lt;file&gt;</code>');
      } else {
        listEl.innerHTML = '';
        rows.forEach(function (w) {
          listEl.appendChild(renderRow(w));
        });
      }
      if (state.name && !rows.some(function (w) { return w.name === state.name; })) {
        state.name = '';
        state.id = '';
        clearDetail();
        deleteBtn.disabled = true;
      }
      setActive(listEl, state.name);
    }).catch(function (e) {
      gcp.listError(listEl, url, e.message);
    });
  }
  function requestDelete(name) {
    return fetch('/console/api/workflows/workflow?name=' + encodeURIComponent(name), { method: 'DELETE' }).then(function (r) {
      if (!r.ok) return r.text().then(function (t) { throw new Error(errorMessage(t)); });
    });
  }
  function handleDeleteSuccess(name, id) {
    showOutcome('deleted ' + id, 'ok');
    if (state.name === name) {
      state.name = '';
      state.id = '';
      clearDetail();
      clearError();
      deleteBtn.disabled = true;
    }
    return loadList();
  }
  var frozenDelete = null;
  gcp.confirmStep(deleteBtn, {
    question: function () {
      frozenDelete = { name: state.name, id: state.id };
      return 'Delete workflow ' + frozenDelete.id + '?';
    },
    onConfirm: function () { return requestDelete(frozenDelete.name); },
    onSuccess: function () { return handleDeleteSuccess(frozenDelete.name, frozenDelete.id); },
    onError: function (e) { showError(e.message); },
  });
  gcp.poll(function () {
    return loadList().then(function () {
      if (state.name) return loadDetail().then(function () { return loadExecutions(); });
      return loadExecutions();
    });
  }, 3000);
};
`

func (s *Service) pageWorkflows(w http.ResponseWriter, _ *http.Request) {
	s.render(w, "workflows.html", "Workflows", workflowsPageID, map[string]any{
		pageScriptKey: template.JS(workflowsPageJS),
	})
}

func (s *Service) apiWorkflows(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/console/api/"+workflowsPageID+"/")
	switch rest {
	case "workflows":
		if r.Method != http.MethodGet {
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		workflows, err := s.opts.Workflows.ConsoleWorkflows()
		if err != nil {
			writeWorkflowErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"workflows": workflows})
	case "executions":
		if r.Method != http.MethodGet {
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		name := r.URL.Query().Get(workflowNameKey)
		if name == "" {
			writeErr(w, http.StatusBadRequest, "name required")
			return
		}
		limit := 0
		if n, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && n > 0 {
			limit = n
		}
		rows, err := s.opts.Workflows.ConsoleExecutions(name, limit)
		if err != nil {
			writeWorkflowErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"executions": rows})
	case "workflow":
		var name string
		if r.Method == http.MethodDelete || r.Method == http.MethodGet {
			name = r.URL.Query().Get(workflowNameKey)
			if name == "" {
				writeErr(w, http.StatusBadRequest, "name required")
				return
			}
		}
		switch r.Method {
		case http.MethodGet:
			wf, err := s.opts.Workflows.ConsoleWorkflow(name)
			if err != nil {
				writeWorkflowErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, wf)
		case http.MethodDelete:
			if err := s.opts.Workflows.ConsoleDeleteWorkflow(name); err != nil {
				writeWorkflowErr(w, err)
				return
			}
			w.WriteHeader(http.StatusOK)
		default:
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	default:
		http.NotFound(w, r)
	}
}

// writeWorkflowErr maps an adapter error into the GCP-style error body via
// errors.As on interface{ StatusCode() int }; a 404 maps to 404 with the
// "workflow not found" message, untyped errors map to 500.
func writeWorkflowErr(w http.ResponseWriter, err error) {
	var coder interface{ StatusCode() int }
	code := http.StatusInternalServerError
	if errors.As(err, &coder) {
		code = coder.StatusCode()
	}
	if code == http.StatusNotFound {
		writeErr(w, http.StatusNotFound, "workflow not found")
		return
	}
	writeErr(w, code, err.Error())
}

package console

import (
	"html/template"
	"net/http"
	"strings"
)

const firestorePageJS = `
window.__page = function () {
  var collEl = document.getElementById('collections');
  var docsEl = document.getElementById('docs');
  var docBreadcrumb = document.getElementById('doc-breadcrumb');
  var docTitle = document.getElementById('doc-title');
  var docName = document.getElementById('doc-name');
  var docNameCode = document.getElementById('doc-name-code');
  var docCopy = document.getElementById('doc-copy');
  var docMeta = document.getElementById('doc-meta');
  var docFields = document.getElementById('doc-fields');
  var deleteBtn = document.getElementById('delete-btn');
  var state = { collection: '', doc: '', docId: '' };

  function setActive(ul, key) {
    Array.prototype.forEach.call(ul.children, function (li) {
      li.classList.toggle('active', li.dataset.key === key);
    });
  }
  function hasItemRows(el) {
    for (var i = 0; i < el.children.length; i++) {
      if (!el.children[i].classList.contains('list-state')) return true;
    }
    return false;
  }
  function errorMessage(text) {
    try {
      var body = JSON.parse(text);
      if (body && body.error && body.error.message) return body.error.message;
    } catch (e) { /* not JSON */ }
    return text || 'request failed';
  }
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
  function hideDetail() {
    docBreadcrumb.hidden = true;
    docBreadcrumb.innerHTML = '';
    docName.hidden = true;
    docNameCode.innerHTML = '';
    docCopy.innerHTML = '';
    docMeta.innerHTML = '';
    docFields.textContent = 'Select a document.';
    docTitle.textContent = 'Document';
  }
  function loadCollections() {
    var url = '/console/api/firestore/collections';
    if (!hasItemRows(collEl)) gcp.listLoading(collEl);
    return gcp.getJSON(url).then(function (data) {
      var rows = data.collections || [];
      collEl.innerHTML = '';
      if (rows.length === 0) {
        gcp.listEmpty(collEl, 'No collections yet.', 'Create one with the <code>Cloud Firestore</code> SDK.');
        return;
      }
      rows.forEach(function (c) {
        var row = gcp.listRow(c, '', { full: c, active: state.collection === c, chevron: true });
        row.dataset.key = c;
        row.addEventListener('click', function () {
          state.collection = c; state.doc = ''; state.docId = '';
          clearOutcome(); hideDetail();
          deleteBtn.disabled = true;
          setActive(collEl, c);
          gcp.listLoading(docsEl);
          loadDocs();
        });
        collEl.appendChild(row);
      });
    }).catch(function (e) { gcp.listError(collEl, url, e.message); });
  }
  function loadDocs() {
    if (!state.collection) return;
    var url = '/console/api/firestore/documents?collection=' + encodeURIComponent(state.collection);
    if (!hasItemRows(docsEl)) gcp.listLoading(docsEl);
    return gcp.getJSON(url).then(function (data) {
      var rows = data.documents || [];
      docsEl.innerHTML = '';
      if (rows.length === 0) {
        gcp.listEmpty(docsEl, 'No documents yet.', 'Create one with the <code>Cloud Firestore</code> SDK.');
        return;
      }
      rows.forEach(function (d) {
        var meta = '';
        if (d.updateTime) meta = gcp.time(d.updateTime, { relative: true }).textContent;
        var row = gcp.listRow(d.id, meta, { full: d.name, active: state.doc === d.name, chevron: true });
        row.dataset.key = d.name;
        row.addEventListener('click', function () {
          state.doc = d.name; state.docId = d.id;
          clearOutcome();
          deleteBtn.disabled = false;
          setActive(docsEl, d.name);
          loadDoc();
        });
        docsEl.appendChild(row);
      });
    }).catch(function (e) { gcp.listError(docsEl, url, e.message); });
  }
  function metaSpan(label, value) {
    var span = gcp.el('span');
    span.appendChild(gcp.el('b', { text: label }));
    span.appendChild(gcp.time(value, { relative: true }));
    return span;
  }
  function renderDocDetail(data) {
    var segs = state.doc.split('/');
    var docId = segs[segs.length - 1];
    var parent = segs.slice(0, -1).pop();
    docTitle.textContent = 'Document';
    docBreadcrumb.innerHTML = '';
    docBreadcrumb.appendChild(gcp.breadcrumb(parent, docId));
    docBreadcrumb.hidden = false;
    docNameCode.innerHTML = gcp.code(state.doc);
    docCopy.innerHTML = '';
    docCopy.appendChild(gcp.copyButton(state.doc));
    docName.hidden = false;
    docMeta.innerHTML = '';
    docMeta.appendChild(metaSpan('createTime', data.createTime));
    docMeta.appendChild(metaSpan('updateTime', data.updateTime));
    docFields.textContent = JSON.stringify(data.fields || {}, null, 2);
  }
  function loadDoc() {
    if (!state.doc) return;
    hideDetail();
    return gcp.getJSON('/console/api/firestore/document?name=' + encodeURIComponent(state.doc)).then(function (data) {
      renderDocDetail(data);
    }).catch(function (e) { docFields.textContent = 'error: ' + e.message; });
  }

  var frozenDelete = null;
  gcp.confirmStep(deleteBtn, {
    question: function () {
      frozenDelete = { doc: state.doc, docId: state.docId };
      return 'Delete document ' + frozenDelete.docId + '?';
    },
    onConfirm: function () {
      return fetch('/console/api/firestore/document?name=' + encodeURIComponent(frozenDelete.doc), { method: 'DELETE' }).then(function (r) {
        if (!r.ok) return r.text().then(function (t) { throw new Error(errorMessage(t)); });
      });
    },
    onSuccess: function () {
      showOutcome('deleted ' + frozenDelete.docId, 'ok');
      if (state.doc === frozenDelete.doc) {
        state.doc = '';
        state.docId = '';
        setActive(docsEl, '');
        hideDetail();
        deleteBtn.disabled = true;
      }
      loadDocs();
    },
    onError: function (e) { showOutcome(e.message, 'error'); },
  });

  loadCollections();
};
`

func (s *Service) pageFirestore(w http.ResponseWriter, _ *http.Request) {
	s.render(w, "firestore.html", "Firestore", "firestore", map[string]any{
		"PageScript": template.JS(firestorePageJS),
	})
}

func (s *Service) apiFirestore(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/console/api/firestore/")
	switch rest {
	case "collections":
		colls, err := s.opts.Firestore.ConsoleCollections()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"collections": colls})
	case "documents":
		coll := r.URL.Query().Get("collection")
		docs, err := s.opts.Firestore.ConsoleDocuments(coll)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"documents": docs})
	case "document":
		if r.Method != http.MethodGet && r.Method != http.MethodDelete {
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		name := r.URL.Query().Get("name")
		if name == "" {
			writeErr(w, http.StatusBadRequest, "name required")
			return
		}
		if r.Method == http.MethodDelete {
			if err := s.opts.Firestore.ConsoleDeleteDocument(name); err != nil {
				if err.Error() == "document not found" {
					writeErr(w, http.StatusNotFound, err.Error())
				} else {
					writeErr(w, http.StatusInternalServerError, err.Error())
				}
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		doc, err := s.opts.Firestore.ConsoleDocument(name)
		if err != nil {
			writeErr(w, http.StatusNotFound, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, doc)
	default:
		http.NotFound(w, r)
	}
}

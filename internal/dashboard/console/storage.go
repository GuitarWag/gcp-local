package console

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const storagePageJS = `
window.__page = function () {
  var bucketsEl = document.getElementById('buckets');
  var objectsEl = document.getElementById('objects');
  var previewTitle = document.getElementById('preview-title');
  var previewFull = document.getElementById('preview-full');
  var previewFullName = document.getElementById('preview-full-name');
  var previewFullCopy = document.getElementById('preview-full-copy');
  var previewMeta = document.getElementById('preview-meta');
  var previewBody = document.getElementById('preview-body');
  var uploadForm = document.getElementById('upload');
  var uploadStatus = document.getElementById('upload-status');
  var deleteStatus = document.getElementById('delete-status');
  var deleteBtn = document.getElementById('delete');
  var downloadBtn = document.getElementById('download');
  var bucketsCount = document.getElementById('buckets-count');
  var objectsCount = document.getElementById('objects-count');
  var state = { bucket: '', object: '' };

  function showsRows(el) {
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

  function relTime(value) {
    return gcp.time(value, { relative: true });
  }

  function metaLine(parts) {
    var meta = gcp.el('div', { class: 'list-row-meta' });
    var first = true;
    parts.forEach(function (p) {
      var text = p && p.nodeType ? p.textContent : String(p == null ? '' : p);
      if (!text) return;
      if (!first) meta.appendChild(document.createTextNode(' · '));
      first = false;
      meta.appendChild(p && p.nodeType ? p : document.createTextNode(text));
    });
    return first ? null : meta;
  }

  function rowMeta(li, meta) {
    if (meta) li.querySelector('.list-row-body').appendChild(meta);
  }

  function fullResourceName() {
    if (!state.bucket) return '';
    if (state.object) return 'gs://' + state.bucket + '/' + state.object;
    return 'gs://' + state.bucket;
  }

  function setFullName(text) {
    previewFull.style.display = text ? '' : 'none';
    previewFullName.textContent = text;
    previewFullCopy.innerHTML = '';
    if (text) previewFullCopy.appendChild(gcp.copyButton(text));
  }

  function metaSpan(label, value) {
    var span = gcp.el('span', null, [gcp.el('b', { text: label })]);
    if (value === '' || value === null || value === undefined) return span;
    span.appendChild(gcp.el('code', { class: 'code', html: gcp.code(String(value)) }));
    return span;
  }

  function countText(n, singular, plural) {
    return n === 1 ? '1 ' + singular : n + ' ' + plural;
  }

  function loadBuckets() {
    var url = '/console/api/storage/buckets';
    if (!showsRows(bucketsEl)) gcp.listLoading(bucketsEl);
    return gcp.getJSON(url).then(function (data) {
      var buckets = data.buckets || [];
      bucketsEl.innerHTML = '';
      bucketsCount.textContent = countText(buckets.length, 'bucket', 'buckets');
      if (buckets.length === 0) {
        gcp.listEmpty(bucketsEl, 'No buckets yet.', '<code>gcloud storage buckets create gs://&lt;bucket&gt;</code>');
        return;
      }
      buckets.forEach(function (b) {
        var meta = metaLine([b.class, b.location, relTime(b.updated)]);
        var li = gcp.listRow(b.name, '', {
          full: 'gs://' + b.name,
          chevron: true,
          active: state.bucket === b.name,
        });
        rowMeta(li, meta);
        li.dataset.name = b.name;
        li.addEventListener('click', function () {
          state.bucket = b.name;
          state.object = '';
          deleteBtn.disabled = true;
          setActive(bucketsEl, b.name);
          setFullName(fullResourceName());
          gcp.listLoading(objectsEl);
          loadObjects();
          previewBody.textContent = 'Select an object to preview.';
          previewMeta.innerHTML = '';
          previewTitle.textContent = 'Preview';
        });
        bucketsEl.appendChild(li);
      });
    }).catch(function (e) {
      gcp.listError(bucketsEl, url, e.message);
    });
  }

  function loadObjects() {
    if (!state.bucket) {
      objectsEl.innerHTML = '';
      objectsCount.textContent = '0 objects';
      return;
    }
    var url = '/console/api/storage/objects?bucket=' + encodeURIComponent(state.bucket);
    if (!showsRows(objectsEl)) gcp.listLoading(objectsEl);
    return gcp.getJSON(url).then(function (data) {
      objectsEl.innerHTML = '';
      var objects = data.objects || [];
      objectsCount.textContent = countText(objects.length, 'object', 'objects');
      if (objects.length === 0) {
        gcp.listEmpty(objectsEl, 'No objects in this bucket yet.', '<code>gcloud storage cp &lt;file&gt; gs://&lt;bucket&gt;/&lt;object&gt;</code>');
        return;
      }
      objects.forEach(function (o) {
        var meta = metaLine([o.size, o.contentType, relTime(o.updated)]);
        var li = gcp.listRow(o.name, '', {
          full: 'gs://' + state.bucket + '/' + o.name,
          chevron: true,
          active: state.object === o.name,
        });
        rowMeta(li, meta);
        li.dataset.name = o.name;
        li.addEventListener('click', function () {
          state.object = o.name;
          deleteBtn.disabled = false;
          setActive(objectsEl, o.name);
          setFullName(fullResourceName());
          loadPreview();
        });
        objectsEl.appendChild(li);
      });
    }).catch(function (e) {
      gcp.listError(objectsEl, url, e.message);
    });
  }

  function loadPreview() {
    if (!state.bucket || !state.object) return;
    previewTitle.textContent = 'Preview · ' + state.object;
    return gcp.getJSON('/console/api/storage/preview?bucket=' + encodeURIComponent(state.bucket) + '&object=' + encodeURIComponent(state.object) + '&maxBytes=8192').then(function (data) {
      previewMeta.innerHTML = '';
      previewMeta.appendChild(metaSpan('mode', data.isText ? 'text' : 'hex'));
      [['type', data.contentType], ['size', data.size], ['updated', data.updated], ['md5', data.md5]].forEach(function (kv) {
        if (!kv[1]) return;
        previewMeta.appendChild(metaSpan(kv[0], kv[1]));
      });
      previewBody.innerHTML = gcp.code(data.body || '');
    }).catch(function (e) { previewBody.textContent = 'error: ' + e.message; });
  }

  uploadForm.addEventListener('submit', function (ev) {
    ev.preventDefault();
    if (!state.bucket) { uploadStatus.textContent = 'select a bucket first'; return; }
    var fd = new FormData(uploadForm);
    var obj = fd.get('object'), body = fd.get('body') || '';
    fetch('/console/api/storage/upload?bucket=' + encodeURIComponent(state.bucket) + '&object=' + encodeURIComponent(obj), {
      method: 'POST',
      headers: { 'content-type': 'text/plain' },
      body: body,
    }).then(function (r) {
      if (!r.ok) return r.text().then(function (t) { throw new Error(t); });
      uploadStatus.textContent = 'uploaded ' + obj;
      loadObjects();
    }).catch(function (e) { uploadStatus.textContent = 'error: ' + e.message; });
  });

  var frozenDelete = null;
  gcp.confirmStep(deleteBtn, {
    question: function () {
      frozenDelete = { bucket: state.bucket, object: state.object };
      return 'Delete object ' + frozenDelete.object + '?';
    },
    onConfirm: function () {
      return fetch('/console/api/storage/object?bucket=' + encodeURIComponent(frozenDelete.bucket) + '&object=' + encodeURIComponent(frozenDelete.object), { method: 'DELETE' }).then(function (res) {
        if (res.status === 204) return;
        return res.text().then(function (t) {
          var msg = t;
          try { msg = JSON.parse(t).error.message; } catch (e) {}
          throw new Error(msg);
        });
      });
    },
    onSuccess: function () {
      deleteStatus.textContent = 'deleted ' + frozenDelete.object;
      if (state.bucket === frozenDelete.bucket && state.object === frozenDelete.object) {
        state.object = '';
        setFullName(fullResourceName());
        previewTitle.textContent = 'Preview';
        previewMeta.innerHTML = '';
        previewBody.textContent = 'Select an object to preview.';
        deleteBtn.disabled = true;
      }
      loadObjects();
    },
    onError: function (e) { deleteStatus.textContent = 'error: ' + e.message; },
  });

  downloadBtn.addEventListener('click', function () {
    if (!state.bucket || !state.object) { return; }
    fetch('/console/api/storage/download?bucket=' + encodeURIComponent(state.bucket) + '&object=' + encodeURIComponent(state.object)).then(function (res) {
      if (res.ok) {
        return res.blob().then(function (blob) {
          var url = URL.createObjectURL(blob);
          var a = document.createElement('a');
          a.href = url;
          a.download = state.object;
          document.body.appendChild(a);
          a.click();
          document.body.removeChild(a);
          URL.revokeObjectURL(url);
        });
      }
      return res.text().then(function (t) {
        var msg = t;
        try { msg = JSON.parse(t).error.message; } catch (e) {}
        deleteStatus.textContent = 'error: ' + msg;
      });
    }).catch(function (e) { deleteStatus.textContent = 'error: ' + e.message; });
  });

  loadBuckets();
};
`

const storageDescription = "Cloud Storage is a fully managed object store that stores and serves unstructured data as objects in buckets."
const storageDivergences = "JSON + XML APIs (GET/PUT/DELETE); multipart and chunked resumable uploads with status query + 308 Resume Incomplete"
const storageDocsURL = "https://cloud.google.com/storage/docs"

type storagePanelSurface struct {
	Name        string
	Served      []string
	Unsupported []string
}

type storagePanelView struct {
	Title       string
	Description string
	EnvVar      string
	Caveat      string
	Divergences template.HTML
	DocsURL     string
	StorageKey  string
	Note        string
	Surfaces    []storagePanelSurface
}

type storagePanelDoc struct {
	Caveat string `json:"caveat"`
	Rest   struct {
		Served      []string `json:"served"`
		Unsupported []string `json:"unsupported"`
	} `json:"rest"`
}

func buildStoragePanel(host string) storagePanelView {
	p := storagePanelView{
		Title:       "About this service",
		Description: storageDescription,
		EnvVar:      "export STORAGE_EMULATOR_HOST=http://" + host,
		Divergences: template.HTML(storageDivergences),
		DocsURL:     storageDocsURL,
		StorageKey:  "gcp-local:panel:storage",
	}
	data, err := storagePanelData()
	if err != nil {
		p.Note = "Method lists unavailable — the embedded panel data could not be read."
		return p
	}
	var doc storagePanelDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		p.Note = "Method lists unavailable — the embedded panel data could not be parsed."
		return p
	}
	p.Caveat = doc.Caveat
	p.Surfaces = []storagePanelSurface{
		{Name: "REST v1", Served: doc.Rest.Served, Unsupported: doc.Rest.Unsupported},
	}
	return p
}

func (s *Service) pageStorage(w http.ResponseWriter, r *http.Request) {
	s.render(w, "storage.html", "Cloud Storage", "storage", map[string]any{
		"PageScript": template.JS(storagePageJS),
		"Panel":      buildStoragePanel(r.Host),
	})
}

func (s *Service) apiStorage(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/console/api/storage/")
	switch rest {
	case "buckets":
		buckets, err := s.opts.Storage.ConsoleBuckets()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"buckets": buckets})
	case "objects":
		bucket := r.URL.Query().Get("bucket")
		if bucket == "" {
			writeErr(w, http.StatusBadRequest, "bucket required")
			return
		}
		objs, err := s.opts.Storage.ConsoleObjects(bucket)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"objects": objs})
	case "preview":
		bucket := r.URL.Query().Get("bucket")
		object := r.URL.Query().Get("object")
		maxBytes := 8192
		if v := r.URL.Query().Get("maxBytes"); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 1<<20 {
				maxBytes = n
			}
		}
		rec, err := s.opts.Storage.ConsoleObjectPreview(bucket, object, maxBytes)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, rec)
	case "object":
		if r.Method != http.MethodDelete {
			writeErr(w, http.StatusMethodNotAllowed, "DELETE required")
			return
		}
		bucket := r.URL.Query().Get("bucket")
		if bucket == "" {
			writeErr(w, http.StatusBadRequest, "bucket required")
			return
		}
		object := r.URL.Query().Get("object")
		if object == "" {
			writeErr(w, http.StatusBadRequest, "object required")
			return
		}
		err := s.opts.Storage.ConsoleDelete(bucket, object)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	case "upload":
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, "POST required")
			return
		}
		bucket := r.URL.Query().Get("bucket")
		object := r.URL.Query().Get("object")
		// Console upload caps bodies at 1 MiB — the console is for
		// inspection, not bulk loading; large uploads should use the
		// real GCS path.
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		ct := r.Header.Get("Content-Type")
		if err := s.opts.Storage.ConsoleUpload(bucket, object, ct, body); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "object": object, "bytes": len(body)})
	case "download":
		bucket := r.URL.Query().Get("bucket")
		if bucket == "" {
			writeErr(w, http.StatusBadRequest, "bucket required")
			return
		}
		object := r.URL.Query().Get("object")
		if object == "" {
			writeErr(w, http.StatusBadRequest, "object required")
			return
		}
		body, contentType, err := s.opts.Storage.ConsoleDownload(bucket, object)
		if err != nil {
			var coder interface{ StatusCode() int }
			code := http.StatusInternalServerError
			if errors.As(err, &coder) {
				code = coder.StatusCode()
			}
			writeErr(w, code, err.Error())
			return
		}
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename=%q`, object))
		http.ServeContent(w, r, object, time.Time{}, bytes.NewReader(body))
	default:
		http.NotFound(w, r)
	}
}

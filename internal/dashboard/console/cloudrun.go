package console

import (
	"bytes"
	"encoding/json"
	"html/template"
	"net/http"
	"strings"
)

// Cloud Run and Cloud Functions share the same Service type — only the
// labels and underlying namespace differ. We render them with the same
// template parameterised by Kind ("service" or "function").
const (
	cloudrunPageID          = "cloudrun"
	functionsPageID         = "functions"
	cloudrunBootstrapTagID  = "cloudrun-bootstrap"
	functionsBootstrapTagID = "functions-bootstrap"
)

const bootstrapJSONKey = "BootstrapJSON"

const cloudrunPageJS = `
window.__page = function () {
  var basePath = window.__consoleBasePath;
  var resourceParent = window.__resourceParent || 'Resources';
  var resourceNoun = window.__resourceNoun || 'resources';
  var resources = [];
  var selectedName = '';
  var emptySentence = '';
  var emptyHint = '';

  var tEl = document.getElementById('resources');
  var countEl = document.getElementById('result-count');

  function bootstrapData() {
    var el = document.getElementById(basePath + '-bootstrap');
    if (!el || !el.textContent || !el.textContent.trim()) return null;
    try {
      var data = JSON.parse(el.textContent);
      if (data && (Array.isArray(data.resources) || data.emptySentence || data.emptyHint)) return data;
    } catch (e) { /* fall back to the list endpoint */ }
    return null;
  }

  function selected() {
    for (var i = 0; i < resources.length; i++) {
      if (resources[i].name === selectedName) return resources[i];
    }
    return null;
  }

  function pluralize(n, noun) {
    return n === 1 ? noun.replace(/s$/, '') : noun;
  }

  function renderCount() {
    countEl.textContent = resources.length + ' ' + pluralize(resources.length, resourceNoun);
  }

  function kvRow(key, value, opts) {
    opts = opts || {};
    var valueTd;
    if (opts.time) {
      valueTd = gcp.el('td', { class: 'mono' }, [gcp.time(value)]);
    } else if (opts.code) {
      valueTd = gcp.el('td', { class: 'mono', html: gcp.code(value) });
    } else {
      valueTd = gcp.el('td', { text: value, class: 'mono' });
    }
    return gcp.el('tr', null, [
      gcp.el('td', { text: key, class: 'muted' }),
      valueTd,
    ]);
  }

  function kvTable(id, obj, coded) {
    var tbody = document.getElementById(id);
    tbody.innerHTML = '';
    var keys = obj ? Object.keys(obj).sort() : [];
    if (keys.length === 0) {
      tbody.appendChild(gcp.el('tr', null, [
        gcp.el('td', { text: '(none)', class: 'muted', colspan: '2' }),
      ]));
      return;
    }
    keys.forEach(function (k) {
      tbody.appendChild(kvRow(k, obj[k], coded ? { code: true } : {}));
    });
  }

  function headFromResource(r) {
    var head = document.getElementById('panel-head');
    head.innerHTML = '';
    var crumb = gcp.breadcrumb(resourceParent, r.name || '');
    var leaf = crumb.querySelector('.breadcrumb-part.current');
    if (leaf) {
      leaf.style.minWidth = '0';
      leaf.style.overflow = 'hidden';
      leaf.style.textOverflow = 'ellipsis';
      leaf.style.whiteSpace = 'nowrap';
      leaf.title = r.name || '';
    }
    head.appendChild(crumb);
    head.appendChild(gcp.copyButton(r.name || ''));
  }

  function renderPanel() {
    var empty = document.getElementById('panel-empty');
    var panel = document.getElementById('panel');
    var head = document.getElementById('panel-head');
    var r = selected();
    if (!r) {
      empty.hidden = false;
      panel.hidden = true;
      head.innerHTML = '';
      return;
    }
    empty.hidden = true;
    panel.hidden = false;

    headFromResource(r);

    var kv = document.getElementById('panel-kv');
    kv.innerHTML = '';
    kv.appendChild(kvRow('Name', r.name || '', { code: true }));
    kv.appendChild(kvRow('Backend URL', r.backendUrl || '(no backend configured)', { code: true }));
    kv.appendChild(kvRow('Created', r.createTime || '', { time: true }));

    var cmd = document.getElementById('panel-command');
    if (Array.isArray(r.command) && r.command.length > 0) {
      cmd.textContent = r.command.join('\n');
      cmd.style.color = '';
    } else {
      cmd.textContent = '(no command)';
      cmd.style.color = 'var(--text-tertiary)';
    }

    kvTable('panel-env', r.env, true);
    kvTable('panel-labels', r.labels, true);
  }

  function render() {
    renderCount();
    tEl.innerHTML = '';
    if (resources.length === 0) {
      gcp.listEmpty(tEl, emptySentence, emptyHint);
      renderPanel();
      return;
    }
    resources.forEach(function (r) {
      var tr = gcp.el('tr', null, [
        gcp.el('td', { class: 'mono', html: gcp.code(r.name || '') }),
        gcp.el('td', { class: 'mono', html: gcp.code(r.backendUrl || '(no backend configured)') }),
        gcp.el('td', null, [gcp.time(r.createTime || '')]),
      ]);
      tr.style.cursor = 'pointer';
      if (r.name === selectedName) {
        tr.style.background = 'var(--primary-light)';
        tr.style.boxShadow = 'inset 3px 0 0 0 var(--primary)';
      }
      tr.addEventListener('click', function () {
        selectedName = r.name;
        render();
      });
      tEl.appendChild(tr);
    });
    renderPanel();
  }

  function hasRows() {
    return tEl.querySelector('tr:not(.list-state)') !== null;
  }

  function load() {
    var url = '/console/api/' + basePath + '/list';
    if (!hasRows()) gcp.listLoading(tEl);
    return gcp.getJSON(url).then(function (data) {
      resources = (data && Array.isArray(data.resources)) ? data.resources : [];
      render();
    }).catch(function (e) {
      gcp.listError(tEl, url, e.message);
    });
  }

  var bootstrap = bootstrapData();
  if (bootstrap) {
    if (Array.isArray(bootstrap.resources)) resources = bootstrap.resources;
    emptySentence = bootstrap.emptySentence || '';
    emptyHint = bootstrap.emptyHint || '';
  }
  render();
  gcp.poll(load, 3000);
};
`

func (s *Service) pageCloudRun(w http.ResponseWriter, _ *http.Request) {
	s.render(w, "cloudrun.html", "Cloud Run", cloudrunPageID, map[string]any{
		pageScriptKey:    template.JS("window.__consoleBasePath = '" + cloudrunPageID + "';" +
			"window.__resourceParent = 'Cloud Run';" +
			"window.__resourceNoun = 'services';" + cloudrunPageJS),
		bootstrapJSONKey: template.JS(s.cloudrunBootstrap(s.opts.CloudRun, "No services yet.", "<code>gcloud run deploy &lt;service&gt;</code>")),
		"BootstrapID":    cloudrunBootstrapTagID,
		"ResourceLabel":  "Services",
		"ResourceNote":   "Cloud Run services. Real Cloud Run boots containers; this emulator proxies invoke requests to a configured backendUrl.",
		"SelectText":     "Select a service to see its command, env and labels.",
		"EmptySentence":  "No services yet.",
		"EmptyHintHTML":  template.HTML("<code>gcloud run deploy &lt;service&gt;</code>"),
	})
}

func (s *Service) pageFunctions(w http.ResponseWriter, _ *http.Request) {
	s.render(w, "cloudrun.html", "Cloud Functions", functionsPageID, map[string]any{
		pageScriptKey:    template.JS("window.__consoleBasePath = '" + functionsPageID + "';" +
			"window.__resourceParent = 'Cloud Functions';" +
			"window.__resourceNoun = 'functions';" + cloudrunPageJS),
		bootstrapJSONKey: template.JS(s.cloudrunBootstrap(s.opts.Functions, "No functions yet.", "<code>gcloud functions deploy &lt;function&gt;</code>")),
		"BootstrapID":    functionsBootstrapTagID,
		"ResourceLabel":  "Functions",
		"ResourceNote":   "Cloud Functions. Same proxy model as Cloud Run; no subprocess execution.",
		"SelectText":     "Select a function to see its command, env and labels.",
		"EmptySentence":  "No functions yet.",
		"EmptyHintHTML":  template.HTML("<code>gcloud functions deploy &lt;function&gt;</code>"),
	})
}

// cloudrunBootstrap embeds the current resources and the page's static empty
// sentence and hint into the page so the HTML body carries the seeded data.
// A store error or failed marshal embeds nothing, and the page falls back
// to the list endpoint.
func (s *Service) cloudrunBootstrap(svc ConsoleCloudRun, emptySentence, emptyHint string) string {
	payload := map[string]any{
		"emptySentence": emptySentence,
		"emptyHint":     emptyHint,
	}
	if resources, err := svc.ConsoleResources(); err == nil {
		payload["resources"] = resources
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	// Escape HTML delimiters so a value with </script> cannot close the tag.
	raw = bytes.ReplaceAll(raw, []byte("&"), []byte("\\u0026"))
	raw = bytes.ReplaceAll(raw, []byte("<"), []byte("\\u003c"))
	raw = bytes.ReplaceAll(raw, []byte(">"), []byte("\\u003e"))
	return string(raw)
}

func (s *Service) apiCloudRun(w http.ResponseWriter, r *http.Request) {
	s.cloudrunList(w, r, s.opts.CloudRun)
}
func (s *Service) apiFunctions(w http.ResponseWriter, r *http.Request) {
	s.cloudrunList(w, r, s.opts.Functions)
}

func (s *Service) cloudrunList(w http.ResponseWriter, r *http.Request, svc ConsoleCloudRun) {
	if !strings.HasSuffix(r.URL.Path, "/list") {
		http.NotFound(w, r)
		return
	}
	res, err := svc.ConsoleResources()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"resources": res})
}

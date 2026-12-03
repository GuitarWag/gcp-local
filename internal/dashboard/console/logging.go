package console

import (
	"encoding/json"
	"html/template"
	"net/http"
	"strconv"
)

const loggingPageJS = `
window.__page = function () {
  var tail = document.getElementById('log-tail');
  var filterEl = document.getElementById('filter');
  var statusEl = document.getElementById('status');
  var pauseEl = document.getElementById('pause');
  var paused = false;
  var hovered = false;
  var lastNewest = '';

  tail.addEventListener('mouseenter', function () { hovered = true; });
  tail.addEventListener('mouseleave', function () { hovered = false; });
  pauseEl.addEventListener('click', function () {
    paused = !paused;
    pauseEl.textContent = paused ? 'Resume' : 'Pause';
  });

  function hasItems() {
    for (var i = 0; i < tail.children.length; i++) {
      if (!tail.children[i].classList.contains('list-state')) return true;
    }
    return false;
  }

  function fetchEntries() {
    if (paused || hovered) { statusEl.textContent = paused ? 'paused' : 'hover paused'; return; }
    var url = '/console/api/logging/entries?limit=200';
    var f = filterEl.value.trim();
    if (f) url += '&filter=' + encodeURIComponent(f);
    if (!hasItems()) gcp.listLoading(tail);
    return gcp.getJSON(url).then(function (data) {
      var entries = data.entries || [];
      if (!entries.length) {
        lastNewest = '';
        statusEl.textContent = '0 loaded · 0 shown';
        gcp.listEmpty(tail, 'No logs yet.', '<code>gcloud logging write &lt;log&gt; "&lt;payload&gt;"</code>');
        return;
      }
      var newest = String((entries[0] && entries[0].timestamp) || '');
      var fresh = newest !== lastNewest;
      lastNewest = newest;
      tail.innerHTML = '';
      for (var i = 0; i < entries.length; i++) {
        var e = entries[i];
        tail.appendChild(gcp.el('div', { class: 'log-row s-' + (e.severity || 'DEFAULT') }, [
          gcp.el('span', { class: 'ts', text: e.timestamp || '' }),
          gcp.el('span', { class: 'sev', text: e.severity || 'DEFAULT' }),
          gcp.el('span', { class: 'msg', text: e.message || '' }),
        ]));
      }
      if (fresh && !hovered) tail.scrollTop = tail.scrollHeight;
      statusEl.textContent = entries.length + ' loaded · ' + tail.children.length + ' shown';
    }).catch(function (e) {
      statusEl.textContent = 'error: ' + e.message;
      gcp.listError(tail, url, e.message);
    });
  }

  gcp.poll(fetchEntries, 1000);
};
`

const loggingDescription = "Cloud Logging is a fully managed service that lets you store, search, analyze and alert on log data and events from Google Cloud and AWS."
const loggingDocsURL = "https://cloud.google.com/logging"

func buildLoggingPanel() pubsubPanelView {
	p := pubsubPanelView{
		Title:       "About this service",
		Description: loggingDescription,
		Divergences: "WriteLogEntries + ListLogEntries only, with a filter subset (severity, logName, resource.type, resource.labels.*, timestamp, AND).",
		DocsURL:     loggingDocsURL,
		StorageKey:  "gcp-local:panel:logging",
	}
	data, err := loggingPanelData()
	if err != nil {
		p.Note = "Method lists unavailable — the embedded panel data could not be read."
		return p
	}
	var doc panelJSON
	if err := json.Unmarshal(data, &doc); err != nil {
		p.Note = "Method lists unavailable — the embedded panel data could not be parsed."
		return p
	}
	p.Caveat = doc.Caveat
	p.Surfaces = []pubsubPanelSurface{
		{Name: "REST v2", Served: doc.Rest.Served, Unsupported: doc.Rest.Unsupported},
	}
	return p
}

func (s *Service) pageLogging(w http.ResponseWriter, _ *http.Request) {
	s.render(w, "logging.html", "Cloud Logging", "logging", map[string]any{
		"PageScript": template.JS(loggingPageJS),
		"Panel":      buildLoggingPanel(),
	})
}

func (s *Service) apiLogging(w http.ResponseWriter, r *http.Request) {
	// We only expose one sub-route today: entries. Extending here keeps
	// the URL space flat and predictable.
	if r.URL.Path != "/console/api/logging/entries" {
		http.NotFound(w, r)
		return
	}
	limit := 200
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 2000 {
			limit = n
		}
	}
	filter := r.URL.Query().Get("filter")
	entries, err := s.opts.Logging.ConsoleEntries(limit, filter)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

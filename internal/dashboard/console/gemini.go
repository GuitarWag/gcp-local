package console

import (
	"html/template"
	"net/http"
	"strings"
)

// geminiPageID is the sidebar and dispatch id for the Gemini page.
const geminiPageID = "gemini"

const geminiPageJS = `
window.__page = function () {
  var surfaceEl = document.getElementById('surface');
  var stateEl = document.getElementById('state');
  var noteEl = document.getElementById('note');
  gcp.getJSON('/console/api/gemini/status').then(function (data) {
    surfaceEl.textContent = data.surface || '';
    stateEl.textContent = data.state || '';
    noteEl.textContent = data.note || '';
  });
};
`

func (s *Service) pageGemini(w http.ResponseWriter, _ *http.Request) {
	s.render(w, "gemini.html", "Gemini", geminiPageID, map[string]any{
		pageScriptKey: template.JS(geminiPageJS),
	})
}

func (s *Service) apiGemini(w http.ResponseWriter, r *http.Request) {
	if !strings.HasSuffix(r.URL.Path, "/status") {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, http.StatusOK, s.opts.Gemini.ConsoleStatus())
}

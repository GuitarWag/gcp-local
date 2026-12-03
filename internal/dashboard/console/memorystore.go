package console

import (
	"html/template"
	"net/http"
	"strings"
)

const memorystorePageJS = `
window.__page = function () {
  var hostEl = document.getElementById('host');
  var portEl = document.getElementById('port');
  var countEl = document.getElementById('keycount');
  var listEl = document.getElementById('keys');

  function hasItems() {
    for (var i = 0; i < listEl.children.length; i++) {
      if (!listEl.children[i].classList.contains('list-state')) return true;
    }
    return false;
  }

  function load() {
    var url = '/console/api/memorystore/status';
    if (!hasItems()) gcp.listLoading(listEl);
    return gcp.getJSON(url).then(function (data) {
      hostEl.textContent = data.host || '127.0.0.1';
      portEl.textContent = String(data.port || '');
      countEl.textContent = String(data.keyCount || 0);
      var keys = data.keys || [];
      if (!keys.length) {
        gcp.listEmpty(listEl, 'No keys yet.', '<code>redis-cli -h 127.0.0.1 -p &lt;port&gt; SET &lt;key&gt; &lt;value&gt;</code>');
        return;
      }
      listEl.innerHTML = '';
      keys.forEach(function (k) {
        listEl.appendChild(gcp.el('li', { text: k }));
      });
    }).catch(function (e) {
      gcp.listError(listEl, url, e.message);
    });
  }

  gcp.poll(load, 2000);
};
`

func (s *Service) pageMemorystore(w http.ResponseWriter, _ *http.Request) {
	s.render(w, "memorystore.html", "Memorystore", "memorystore", map[string]any{
		"PageScript": template.JS(memorystorePageJS),
	})
}

func (s *Service) apiMemorystore(w http.ResponseWriter, r *http.Request) {
	if !strings.HasSuffix(r.URL.Path, "/status") {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, http.StatusOK, s.opts.Memorystore.ConsoleStatus())
}

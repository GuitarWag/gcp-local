package console

import (
	"html/template"
	"net/http"
	"strings"
)

const monitoringPageJS = `
window.__page = function () {
  var tEl = document.getElementById('series');
  var countEl = document.getElementById('series-count');

  function hasItems() {
    for (var i = 0; i < tEl.children.length; i++) {
      if (!tEl.children[i].classList.contains('list-state')) return true;
    }
    return false;
  }

  function renderLastValue(lv) {
    if (lv == null) return '-';
    if (lv.doubleValue !== undefined || lv.int64Value !== undefined) {
      return String(lv.doubleValue !== undefined ? lv.doubleValue : lv.int64Value);
    }
    if (lv.boolValue !== undefined) return String(lv.boolValue);
    return JSON.stringify(lv);
  }
  function codeCell(value) {
    if (value == null || value === '') return gcp.el('td', { text: '-' });
    var span = gcp.el('span', { class: 'code' });
    span.innerHTML = gcp.code(value);
    return gcp.el('td', null, [span]);
  }
  function timeCell(value) {
    if (value == null || value === '') return gcp.el('td', { text: '-' });
    return gcp.el('td', null, [gcp.time(value)]);
  }
  function load() {
    var url = '/console/api/monitoring/series?limit=200';
    if (!hasItems()) gcp.listLoading(tEl);
    return gcp.getJSON(url).then(function (data) {
      var series = data.series || [];
      if (!series.length) {
        countEl.textContent = '0 series';
        gcp.listEmpty(tEl, 'No time series yet.', 'Write one with the <code>Cloud Monitoring</code> API.');
        return;
      }
      tEl.innerHTML = '';
      series.forEach(function (s) {
        var tr = gcp.el('tr', null, [
          codeCell(s.metricType),
          codeCell(s.resourceType),
          gcp.el('td', { text: s.metricKind || '-' }),
          gcp.el('td', { text: s.valueType || '-' }),
          gcp.el('td', { text: String(s.points || 0), class: 'num' }),
          timeCell(s.lastEndTime),
          gcp.el('td', { text: renderLastValue(s.lastValue) }),
        ]);
        tEl.appendChild(tr);
      });
      countEl.textContent = series.length + ' series';
    }).catch(function (e) {
      gcp.listError(tEl, url, e.message);
    });
  }

  gcp.poll(load, 3000);
};
`

func (s *Service) pageMonitoring(w http.ResponseWriter, _ *http.Request) {
	s.render(w, "monitoring.html", "Cloud Monitoring", "monitoring", map[string]any{
		"PageScript": template.JS(monitoringPageJS),
	})
}

func (s *Service) apiMonitoring(w http.ResponseWriter, r *http.Request) {
	if !strings.HasSuffix(r.URL.Path, "/series") {
		http.NotFound(w, r)
		return
	}
	series, err := s.opts.Monitoring.ConsoleSeries(200)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"series": series})
}

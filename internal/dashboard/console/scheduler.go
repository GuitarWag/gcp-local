package console

import (
	"html/template"
	"net/http"
	"strings"
)

const schedulerPageJS = `
window.__page = function () {
  var jEl = document.getElementById('jobs');
  var countEl = document.getElementById('jobs-count');
  var jobsURL = '/console/api/scheduler/jobs';
  function showingItems(el) {
    for (var i = 0; i < el.children.length; i++) {
      if (!el.children[i].classList.contains('list-state')) return true;
    }
    return false;
  }
  function runNow(j, cell) {
    cell.textContent = 'firing…';
    fetch('/console/api/scheduler/run?name=' + encodeURIComponent(j.name), { method: 'POST' })
      .then(function (r) {
        return r.json().then(function (body) {
          if (!r.ok) {
            throw new Error(body && body.error && body.error.message ? body.error.message : 'error');
          }
          return body;
        });
      })
      .then(function (body) {
        cell.textContent = (body && body.outcome) ? body.outcome : 'ok';
      })
      .catch(function (e) {
        cell.textContent = e.message || 'error';
      });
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
    if (!showingItems(jEl)) gcp.listLoading(jEl);
    return gcp.getJSON(jobsURL).then(function (data) {
      var jobs = data.jobs || [];
      if (jobs.length === 0) {
        gcp.listEmpty(jEl, 'No jobs yet.', "<code>gcloud scheduler jobs create http &lt;job&gt; --schedule '&lt;cron&gt;' --uri &lt;url&gt;</code>");
        countEl.textContent = '0 jobs';
        return;
      }
      jEl.innerHTML = '';
      jobs.forEach(function (j) {
        var cell = gcp.el('td', { text: '' });
        var btnProps = { text: 'Run now', onclick: function () { runNow(j, cell); } };
        if (!j.uri) btnProps.disabled = 'disabled';
        cell.appendChild(gcp.el('button', btnProps));
        var tr = gcp.el('tr', null, [
          codeCell(j.name),
          gcp.el('td', { text: j.schedule || '' }),
          timeCell(j.nextFire),
          gcp.el('td', { text: j.method || '' }),
          codeCell(j.uri),
          cell,
        ]);
        jEl.appendChild(tr);
      });
      countEl.textContent = jobs.length + (jobs.length === 1 ? ' job' : ' jobs');
    }).catch(function (e) {
      gcp.listError(jEl, jobsURL, e.message);
    });
  }
  gcp.poll(load, 3000);
};
`

func (s *Service) pageScheduler(w http.ResponseWriter, _ *http.Request) {
	s.render(w, "scheduler.html", "Cloud Scheduler", "scheduler", map[string]any{
		"PageScript": template.JS(schedulerPageJS),
	})
}

func (s *Service) apiScheduler(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/console/api/scheduler/")
	switch rest {
	case "run":
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		name := r.URL.Query().Get("name")
		if name == "" {
			writeErr(w, http.StatusBadRequest, "missing name parameter")
			return
		}
		result, err := s.opts.Scheduler.ConsoleRunJob(name)
		if err != nil {
			adapterWriteErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	case "jobs":
		jobs, err := s.opts.Scheduler.ConsoleJobs()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"jobs": jobs})
	default:
		http.NotFound(w, r)
	}
}

package console

import (
	"errors"
	"html/template"
	"net/http"
	"strings"
)

const tasksPageJS = `
window.__page = function () {
  var qEl = document.getElementById('queues');
  var tEl = document.getElementById('tasks');
  var tTitle = document.getElementById('tasks-title');
  var countEl = document.getElementById('tasks-count');
  var queuesURL = '/console/api/tasks/queues';
  function tasksURL(queue) {
    return '/console/api/tasks/tasks?queue=' + encodeURIComponent(queue);
  }
  var tableEl = document.querySelector('table.compact');
  var state = { queue: '' };

  function showingItems(el) {
    for (var i = 0; i < el.children.length; i++) {
      if (!el.children[i].classList.contains('list-state')) return true;
    }
    return false;
  }
  function setActive(ul, key) {
    Array.prototype.forEach.call(ul.children, function (li) {
      li.classList.toggle('active', li.dataset.key === key);
    });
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
  tableEl.parentNode.insertBefore(outcomeEl, tableEl.nextSibling);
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
  function loadQueues() {
    if (!showingItems(qEl)) gcp.listLoading(qEl);
    return gcp.getJSON(queuesURL).then(function (data) {
      var queues = data.queues || [];
      if (queues.length === 0) {
        gcp.listEmpty(qEl, 'No queues yet.', '<code>gcloud tasks queues create &lt;queue&gt;</code>');
        return;
      }
      qEl.innerHTML = '';
      queues.forEach(function (q) {
        var li = gcp.listRow(q.id, '', { full: q.name });
        li.dataset.key = q.name;
        li.addEventListener('click', function () {
          state.queue = q.name;
          setActive(qEl, q.name);
          tTitle.textContent = 'Tasks · ' + q.id;
          clearOutcome();
          tEl.innerHTML = '';
          loadTasks();
        });
        qEl.appendChild(li);
      });
    }).catch(function (e) {
      gcp.listError(qEl, queuesURL, e.message);
    });
  }
  function loadTasks() {
    if (!state.queue) return;
    if (!showingItems(tEl)) gcp.listLoading(tEl);
    return gcp.getJSON(tasksURL(state.queue)).then(function (data) {
      var tasks = data.tasks || [];
      countEl.textContent = tasks.length + (tasks.length === 1 ? ' task' : ' tasks');
      if (tasks.length === 0) {
        gcp.listEmpty(tEl, 'No tasks yet.', '<code>gcloud tasks create-http-task --queue &lt;queue&gt; --url &lt;url&gt;</code>');
        return;
      }
      tEl.innerHTML = '';
      tasks.forEach(function (t) {
        var deleteButton = gcp.el('button', { class: 'btn-destructive', text: 'delete' });
        var frozenTask = null;
        gcp.confirmStep(deleteButton, {
          question: function () {
            frozenTask = { name: t.name };
            return 'Delete task ' + (t.id || t.name) + '?';
          },
          onConfirm: function () { return deleteTask(frozenTask.name); },
          onSuccess: function () { showOutcome('deleted ' + (t.id || t.name), 'ok'); return loadTasks(); },
          onError: function (e) { showOutcome(e.message, 'error'); }
        });
        var tr = gcp.el('tr', null, [
          codeCell(t.id),
          gcp.el('td', { text: t.method || '' }),
          codeCell(t.url),
          timeCell(t.scheduleTime),
          timeCell(t.createTime),
          gcp.el('td', null, [deleteButton]),
        ]);
        tEl.appendChild(tr);
      });
    }).catch(function (e) {
      gcp.listError(tEl, tasksURL(state.queue), e.message);
    });
  }
  function deleteTask(name) {
    return fetch('/console/api/tasks/task?name=' + encodeURIComponent(name), { method: 'DELETE' }).then(function (r) {
      if (!r.ok) return r.text().then(function (t) { throw new Error(errorMessage(t)); });
    });
  }
  loadQueues();
  gcp.poll(function () { if (state.queue) return loadTasks(); }, 2000);
};
`

func (s *Service) pageTasks(w http.ResponseWriter, _ *http.Request) {
	s.render(w, "tasks.html", "Cloud Tasks", "tasks", map[string]any{
		"PageScript": template.JS(tasksPageJS),
	})
}

func (s *Service) apiTasks(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/console/api/tasks/")
	switch rest {
	case "queues":
		qs, err := s.opts.Tasks.ConsoleQueues()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"queues": qs})
	case "tasks":
		q := r.URL.Query().Get("queue")
		if q == "" {
			writeErr(w, http.StatusBadRequest, "queue required")
			return
		}
		ts, err := s.opts.Tasks.ConsoleTasks(q)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"tasks": ts})
	case "task":
		if r.Method != http.MethodDelete {
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		name := r.URL.Query().Get("name")
		if name == "" {
			writeErr(w, http.StatusBadRequest, "name required")
			return
		}
		if err := s.opts.Tasks.ConsoleDeleteTask(name); err != nil {
			var coder interface{ StatusCode() int }
			if errors.As(err, &coder) && coder.StatusCode() == http.StatusNotFound {
				writeErr(w, http.StatusNotFound, "task not found")
				return
			}
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		http.NotFound(w, r)
	}
}

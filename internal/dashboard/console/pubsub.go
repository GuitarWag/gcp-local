package console

import (
	"encoding/json"
	"html/template"
	"net/http"
	"strconv"
	"strings"
)

const pubsubPageJS = `
window.__page = function () {
  var topicsEl = document.getElementById('topics');
  var subsEl = document.getElementById('subs');
  var peekEl = document.getElementById('peek');
  var peekTitle = document.getElementById('peek-title');
  var pubForm = document.getElementById('publish');
  var pubStatus = document.getElementById('publish-status');
  var state = { topic: '', sub: '' };

  var prePeekHTML = peekEl.innerHTML;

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
  function loadTopics() {
    var url = '/console/api/pubsub/topics';
    if (!showsRows(topicsEl)) gcp.listLoading(topicsEl);
    return gcp.getJSON(url).then(function (data) {
      var topics = data.topics || [];
      topicsEl.innerHTML = '';
      if (topics.length === 0) {
        gcp.listEmpty(topicsEl, 'No topics yet.', '<code>gcloud pubsub topics create &lt;topic&gt;</code>');
        return;
      }
      topics.forEach(function (t) {
        var li = gcp.el('li', { 'data-name': t.name, text: t.name });
        li.style.cursor = 'pointer';
        li.addEventListener('click', function () {
          state.topic = t.name; state.sub = '';
          setActive(topicsEl, t.name);
          gcp.listLoading(subsEl);
          loadSubs();
          peekEl.innerHTML = prePeekHTML;
          peekTitle.textContent = 'Messages (peek)';
        });
        topicsEl.appendChild(li);
      });
    }).catch(function (e) {
      gcp.listError(topicsEl, url, e.message);
    });
  }
  function loadCounts() {
    if (!state.topic) return Promise.resolve();
    return gcp.getJSON('/console/api/pubsub/counts?topic=' + encodeURIComponent(state.topic)).then(function (data) {
      var byName = {};
      (data.counts || []).forEach(function (c) { byName[c.subscription] = c; });
      var nodes = subsEl.querySelectorAll('.counts');
      for (var i = 0; i < nodes.length; i++) {
        var c = byName[nodes[i].getAttribute('data-for')];
        nodes[i].textContent = c ? (c.queued + ' queued · ' + c.inflight + ' inflight') : '';
      }
    }).catch(function () { /* keep the last counts */ });
  }
  function loadSubs() {
    var url = '/console/api/pubsub/subscriptions';
    if (state.topic) url += '?topic=' + encodeURIComponent(state.topic);
    if (!showsRows(subsEl)) gcp.listLoading(subsEl);
    return gcp.getJSON(url).then(function (data) {
      var subs = data.subscriptions || [];
      subsEl.innerHTML = '';
      if (subs.length === 0) {
        gcp.listEmpty(subsEl, 'No subscriptions yet.', '<code>gcloud pubsub subscriptions create &lt;subscription&gt; --topic &lt;topic&gt;</code>');
        return;
      }
      subs.forEach(function (sub) {
        var subText = sub.name;
        if (sub.ackDeadlineSeconds > 0) subText += '  ' + sub.ackDeadlineSeconds + 's ack';
        if (sub.pushEndpoint) subText += '  (push)';
        var li = gcp.el('li', { 'data-name': sub.name, text: subText });
        li.style.cursor = 'pointer';
        li.style.display = 'block';
        var counts = gcp.el('div', { 'class': 'counts', 'data-for': sub.name, text: '—' });
        counts.style.marginTop = '2px';
        counts.style.fontSize = '12px';
        counts.style.color = 'var(--text-tertiary)';
        counts.style.fontVariantNumeric = 'tabular-nums';
        li.appendChild(counts);
        li.addEventListener('click', function () { state.sub = sub.name; setActive(subsEl, sub.name); gcp.listLoading(peekEl); loadPeek(); });
        subsEl.appendChild(li);
      });
      if (state.topic) loadCounts();
    }).catch(function (e) {
      gcp.listError(subsEl, url, e.message);
    });
  }
  function loadPeek() {
    if (!state.sub) return;
    peekTitle.textContent = 'Messages (peek) · ' + state.sub;
    var url = '/console/api/pubsub/peek?subscription=' + encodeURIComponent(state.sub) + '&limit=20';
    if (!showsRows(peekEl)) gcp.listLoading(peekEl);
    return gcp.getJSON(url).then(function (data) {
      var msgs = data.messages || [];
      peekEl.innerHTML = '';
      if (msgs.length === 0) {
        gcp.listEmpty(peekEl, 'No messages in this subscription yet.', 'Pull some with <code>gcloud pubsub subscriptions pull &lt;subscription&gt;</code>');
        return;
      }
      msgs.forEach(function (m) {
        var attrText = '';
        if (m.attributes) {
          var attrKeys = Object.keys(m.attributes);
          if (attrKeys.length > 0) {
            attrText = attrKeys.map(function (k) { return k + '=' + m.attributes[k]; }).join(' · ');
          }
        }
        var box = gcp.el('div', { class: 'log-row s-INFO' }, [
          gcp.el('span', { class: 'ts', text: m.publishTime || '' }),
          gcp.el('span', { class: 'sev', text: m.messageId || '' }),
          gcp.el('span', { class: 'msg', text: m.data || '' }),
          attrText ? gcp.el('span', { class: 'attrs', text: attrText }) : null,
        ]);
        peekEl.appendChild(box);
      });
    }).catch(function (e) {
      gcp.listError(peekEl, url, e.message);
    });
  }
  pubForm.addEventListener('submit', function (ev) {
    ev.preventDefault();
    if (!state.topic) { pubStatus.textContent = 'select a topic first'; return; }
    var fd = new FormData(pubForm);
    gcp.postJSON('/console/api/pubsub/publish?topic=' + encodeURIComponent(state.topic), { data: fd.get('data') || '' }).then(function (r) {
      pubStatus.textContent = 'published ' + r.messageId;
      if (state.sub) loadPeek();
    }).catch(function (e) { pubStatus.textContent = 'error: ' + e.message; });
  });

  loadTopics();
  loadSubs();
  gcp.poll(function () {
    var p = state.topic ? loadCounts() : Promise.resolve();
    if (state.sub) return Promise.all([p, loadPeek()]);
    return p;
  }, 2000);
};
`

const pubsubDescription = "Cloud Pub/Sub is a fully managed service that lets services publish and subscribe to streams of messages."
const pubsubDocsURL = "https://cloud.google.com/pubsub/docs/overview"

type pubsubPanelSurface struct {
	Name        string
	Served      []string
	Unsupported []string
}

type pubsubPanelView struct {
	Title       string
	Description string
	EnvVar      string
	Caveat      string
	Divergences string
	DocsURL     string
	StorageKey  string
	Surfaces    []pubsubPanelSurface
	Note        string
}

type panelJSON struct {
	Caveat string `json:"caveat"`
	Rest   struct {
		Served      []string `json:"served"`
		Unsupported []string `json:"unsupported"`
	} `json:"rest"`
	Grpc struct {
		Publisher  grpcSurfaceJSON `json:"publisher"`
		Subscriber grpcSurfaceJSON `json:"subscriber"`
	} `json:"grpc"`
}

type grpcSurfaceJSON struct {
	Served      []string `json:"served"`
	Unsupported []string `json:"unsupported"`
}

func buildPubsubPanel(host string) pubsubPanelView {
	p := pubsubPanelView{
		Title:       "About this service",
		Description: pubsubDescription,
		EnvVar:      "export PUBSUB_EMULATOR_HOST=" + host,
		Divergences: "None beyond the unsupported methods listed above",
		DocsURL:     pubsubDocsURL,
		StorageKey:  "gcp-local:panel:pubsub",
	}
	data, err := pubSubPanelData()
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
		{Name: "REST v1", Served: doc.Rest.Served, Unsupported: doc.Rest.Unsupported},
		{Name: "gRPC Publisher", Served: doc.Grpc.Publisher.Served, Unsupported: doc.Grpc.Publisher.Unsupported},
		{Name: "gRPC Subscriber", Served: doc.Grpc.Subscriber.Served, Unsupported: doc.Grpc.Subscriber.Unsupported},
	}
	return p
}

func (s *Service) pagePubSub(w http.ResponseWriter, r *http.Request) {
	s.render(w, "pubsub.html", "Pub/Sub", "pubsub", map[string]any{
		"PageScript": template.JS(pubsubPageJS),
		"Panel":      buildPubsubPanel(r.Host),
	})
}

type pubsubPublishReq struct {
	Data       string            `json:"data"`
	Attributes map[string]string `json:"attributes"`
}

func (s *Service) apiPubSub(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/console/api/pubsub/")
	switch rest {
	case "topics":
		topics, err := s.opts.PubSub.ConsoleTopics()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"topics": topics})
	case "subscriptions":
		subs, err := s.opts.PubSub.ConsoleSubscriptions(r.URL.Query().Get("topic"))
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"subscriptions": subs})
	case "peek":
		sub := r.URL.Query().Get("subscription")
		if sub == "" {
			writeErr(w, http.StatusBadRequest, "subscription required")
			return
		}
		limit := 20
		if v := r.URL.Query().Get("limit"); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 200 {
				limit = n
			}
		}
		msgs, err := s.opts.PubSub.ConsolePeekMessages(sub, limit)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"messages": msgs})
	case "counts":
		topic := r.URL.Query().Get("topic")
		if topic == "" {
			writeErr(w, http.StatusBadRequest, "topic required")
			return
		}
		counts, err := s.opts.PubSub.ConsoleSubscriptionCounts(topic)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"counts": counts})
	case "publish":
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, "POST required")
			return
		}
		topic := r.URL.Query().Get("topic")
		if topic == "" {
			writeErr(w, http.StatusBadRequest, "topic required")
			return
		}
		var req pubsubPublishReq
		_ = json.NewDecoder(r.Body).Decode(&req)
		id, err := s.opts.PubSub.ConsolePublish(topic, []byte(req.Data), req.Attributes)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"messageId": id})
	default:
		http.NotFound(w, r)
	}
}

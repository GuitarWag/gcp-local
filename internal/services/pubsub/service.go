package pubsub

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/GuitarWag/gcp-local/internal/config"
	"github.com/GuitarWag/gcp-local/internal/httpresp"
	"github.com/GuitarWag/gcp-local/internal/state"
)

type Service struct {
	store   state.Store
	project string

	mu     sync.Mutex
	queues map[string][]storedMessage // subscription name -> messages

	// history holds delivered-and-acked messages so seek-to-time can
	// re-mark them unacknowledged when the target precedes their publish
	// time. Snapshot seek ignores it (ADR 20261129-033614: in-memory).
	history map[string][]storedMessage

	// subSeq assigns each backlog entry a per-subscription sequence value
	// when it enters the queue. CreateSnapshot captures the current value
	// as the snapshot offset; seek compares it against entry Seq values.
	// In memory only — lost on restart with the backlog (ADR 20261129-033614).
	subSeq map[string]uint64

	// snapSeq numbers generated snapshot names; a plain counter matches
	// the snap-<n> form the tests can predict.
	snapSeq atomic.Uint64

	msgSeq uint64
	ackSeq uint64

	// Push delivery: one goroutine per push subscription. pushers maps
	// subscription name to its cancel func so DeleteSubscription / Stop can
	// reach in and tear individual workers down.
	pushClient *http.Client
	ctx        context.Context
	cancel     context.CancelFunc
	pushWG     sync.WaitGroup
	pushMu     sync.Mutex
	pushers    map[string]context.CancelFunc
	pushPoll   time.Duration // poll interval; small constant in production, tunable in tests
}

func New(store state.Store, cfg *config.Config) (*Service, error) {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{
		store:      store,
		project:    cfg.Project,
		queues:     map[string][]storedMessage{},
		history:    map[string][]storedMessage{},
		subSeq:     map[string]uint64{},
		pushClient: &http.Client{Timeout: 5 * time.Second},
		ctx:        ctx,
		cancel:     cancel,
		pushers:    map[string]context.CancelFunc{},
		pushPoll:   50 * time.Millisecond,
	}
	for _, t := range cfg.Services.PubSub.Topics {
		topicName := fmt.Sprintf("projects/%s/topics/%s", cfg.Project, t.Name)
		if err := s.putTopic(topicName); err != nil {
			return nil, fmt.Errorf("seed topic %s: %w", t.Name, err)
		}
		for _, sub := range t.Subscriptions {
			subName := fmt.Sprintf("projects/%s/subscriptions/%s", cfg.Project, sub.Name)
			res := subscriptionResource{
				Name:               subName,
				Topic:              topicName,
				AckDeadlineSeconds: 10,
			}
			if sub.PushEndpoint != "" {
				res.PushConfig = &pushConfig{PushEndpoint: sub.PushEndpoint}
			}
			if err := s.putSubscription(res); err != nil {
				return nil, fmt.Errorf("seed subscription %s: %w", sub.Name, err)
			}
			if res.PushConfig != nil {
				s.startPusher(res)
			}
		}
	}
	return s, nil
}

// Stop cancels all push-delivery goroutines and waits for them to exit.
// Safe to call once; subsequent calls are no-ops because cancel idempotently
// closes the context.
func (s *Service) Stop() {
	if s.cancel != nil {
		s.cancel()
	}
	s.pushWG.Wait()
}

func (s *Service) Name() string { return "pubsub" }

func (s *Service) Register(_ *http.ServeMux) {
	// V1 routes are dispatched centrally by the gateway via HandleV1.
}

// HandleV1 handles /v1/projects/{p}/(topics|subscriptions|snapshots)/...
// `parts` is the path split at "/", starting with "projects".
func (s *Service) HandleV1(w http.ResponseWriter, r *http.Request, parts []string) bool {
	if len(parts) < 3 {
		return false
	}
	switch parts[2] {
	case fieldTopics, fieldSubscriptions, fieldSnapshots:
	default:
		return false
	}
	// Collection routes. Topics and subscriptions list on GET; snapshots
	// take the collection route for every method and dispatch inside.
	if len(parts) == 3 {
		switch parts[2] {
		case fieldTopics:
			s.handleTopicsList(w, r, parts[1])
		case fieldSubscriptions:
			s.handleSubscriptionsList(w, r, parts[1])
		case fieldSnapshots:
			s.handleSnapshots(w, r, parts[1], "", "")
		}
		return true
	}
	s.dispatch(w, r)
	return true
}

func (s *Service) writeJSON(w http.ResponseWriter, code int, v any) {
	httpresp.JSON(w, code, v)
}

func (s *Service) writeErr(w http.ResponseWriter, code int, msg string) {
	s.writeJSON(w, code, map[string]any{
		"error": map[string]any{"code": code, "message": msg},
	})
}

// dispatch routes /v1/projects/{project}/{topics|subscriptions|snapshots}/{name}[:action]
func (s *Service) dispatch(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/v1/")
	parts := strings.SplitN(path, "/", 4)
	if len(parts) < 4 {
		s.writeErr(w, http.StatusNotFound, "not found")
		return
	}
	// parts: ["projects", "{project}", "topics|subscriptions|snapshots", "{name}[:action]"]
	kind := parts[2]
	name := parts[3]
	action := ""
	if idx := strings.LastIndex(parts[3], ":"); idx >= 0 {
		action = parts[3][idx+1:]
		name = parts[3][:idx]
	}
	resourceName := fmt.Sprintf("%s/%s/%s/%s", parts[0], parts[1], parts[2], name)

	switch kind {
	case fieldTopics:
		s.handleTopic(w, r, resourceName, action)
	case fieldSubscriptions:
		s.handleSubscription(w, r, resourceName, action)
	case fieldSnapshots:
		s.handleSnapshots(w, r, parts[1], name, action)
	default:
		s.writeErr(w, http.StatusNotFound, "unknown resource: "+kind)
	}
}

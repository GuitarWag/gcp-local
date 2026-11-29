package pubsub

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"sync/atomic"
	"time"
)

type Received struct {
	AckID   string
	Message Message
}

// Sentinel errors shared by the pure-Go API and the REST/gRPC layers.
var (
	ErrInvalidMask      = errors.New("invalid field mask")
	ErrSnapshotMissing  = errors.New("snapshot missing")
	ErrAlreadyDetached  = errors.New("subscription already detached")
	ErrInvalidSeekState = errors.New("seek requires exactly one of time or snapshot")
)

func (s *Service) CreateSubscription(name, topic string, ackDeadline int, pushURL string) error {
	if _, err := s.store.Get(nsTopics, topic); err != nil {
		return ErrTopicMissing
	}
	if _, err := s.store.Get(nsSubscriptions, name); err == nil {
		return ErrAlreadyExists
	}
	if ackDeadline <= 0 {
		ackDeadline = 10
	}
	res := subscriptionResource{
		Name:               name,
		Topic:              topic,
		AckDeadlineSeconds: ackDeadline,
	}
	if pushURL != "" {
		res.PushConfig = &pushConfig{PushEndpoint: pushURL}
	}
	if err := s.putSubscription(res); err != nil {
		return err
	}
	if res.PushConfig != nil {
		s.startPusher(res)
	}
	return nil
}

func (s *Service) getSubscription(name string) (subscriptionResource, error) {
	data, err := s.store.Get(nsSubscriptions, name)
	if err != nil {
		return subscriptionResource{}, ErrSubMissing
	}
	var sub subscriptionResource
	_ = json.Unmarshal(data, &sub)
	return sub, nil
}

func (s *Service) DeleteSubscription(name string) error {
	if err := s.store.Delete(nsSubscriptions, name); err != nil {
		return ErrSubMissing
	}
	s.stopPusher(name)
	s.mu.Lock()
	delete(s.queues, name)
	s.mu.Unlock()
	return nil
}

func (s *Service) PullMessages(subName string, limit int) ([]Received, error) {
	data, err := s.store.Get(nsSubscriptions, subName)
	if err != nil {
		return nil, ErrSubMissing
	}
	var sub subscriptionResource
	_ = json.Unmarshal(data, &sub)
	ackSec := sub.AckDeadlineSeconds
	if ackSec <= 0 {
		ackSec = 10
	}
	if limit <= 0 {
		limit = 10
	}
	now := time.Now()
	deadline := now.Add(time.Duration(ackSec) * time.Second)

	s.mu.Lock()
	defer s.mu.Unlock()
	q := s.queues[subName]
	out := make([]Received, 0, limit)
	for i := range q {
		if len(out) >= limit {
			break
		}
		if !q[i].available(now) {
			continue
		}
		ackID := fmt.Sprintf("ack-%d", atomic.AddUint64(&s.ackSeq, 1))
		q[i].Inflight = true
		q[i].Deadline = deadline
		q[i].AckID = ackID
		raw, _ := base64.StdEncoding.DecodeString(q[i].Message.Data)
		out = append(out, Received{
			AckID: ackID,
			Message: Message{
				ID:          q[i].Message.MessageID,
				Data:        raw,
				Attributes:  q[i].Message.Attributes,
				OrderingKey: q[i].Message.OrderingKey,
				PublishTime: q[i].Message.PublishTime,
			},
		})
	}
	return out, nil
}

func (s *Service) Acknowledge(subName string, ackIDs []string) error {
	if _, err := s.store.Get(nsSubscriptions, subName); err != nil {
		return ErrSubMissing
	}
	if len(ackIDs) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(ackIDs))
	for _, id := range ackIDs {
		set[id] = struct{}{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	q := s.queues[subName]
	kept := q[:0]
	for _, m := range q {
		if _, ok := set[m.AckID]; ok && m.Inflight {
			continue
		}
		kept = append(kept, m)
	}
	s.queues[subName] = kept
	return nil
}

// ModifyAckDeadline updates the ack deadline for inflight messages. sec<=0
// nacks the messages so they become immediately available for redelivery.
func (s *Service) ModifyAckDeadline(subName string, ackIDs []string, sec int) error {
	if _, err := s.store.Get(nsSubscriptions, subName); err != nil {
		return ErrSubMissing
	}
	if len(ackIDs) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(ackIDs))
	for _, id := range ackIDs {
		set[id] = struct{}{}
	}
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	q := s.queues[subName]
	for i := range q {
		if _, ok := set[q[i].AckID]; !ok {
			continue
		}
		if sec <= 0 {
			q[i].Inflight = false
			q[i].Deadline = time.Time{}
		} else {
			q[i].Deadline = now.Add(time.Duration(sec) * time.Second)
		}
	}
	return nil
}

func (s *Service) ListSubscriptions(projectPrefix string) ([]string, error) {
	subs, err := s.listSubscriptionResources(projectPrefix)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(subs))
	for _, sub := range subs {
		out = append(out, sub.Name)
	}
	return out, nil
}

// listSubscriptionResources decodes every subscription under projectPrefix.
// The result is sorted by name so list output is stable across calls.
func (s *Service) listSubscriptionResources(projectPrefix string) ([]subscriptionResource, error) {
	all, err := s.store.List(nsSubscriptions, projectPrefix)
	if err != nil {
		return nil, err
	}
	out := make([]subscriptionResource, 0, len(all))
	for _, v := range all {
		var sub subscriptionResource
		if json.Unmarshal(v, &sub) != nil {
			continue
		}
		out = append(out, sub)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// subscriptionJSON maps a stored subscription onto the REST list shape.
func subscriptionJSON(sub subscriptionResource) map[string]any {
	out := map[string]any{
		"name":               sub.Name,
		"topic":              sub.Topic,
		"ackDeadlineSeconds": sub.AckDeadlineSeconds,
	}
	if sub.PushConfig != nil {
		out["pushConfig"] = sub.PushConfig
	}
	if len(sub.Labels) > 0 {
		out["labels"] = sub.Labels
	}
	return out
}

func (s *Service) handleSubscriptionsList(w http.ResponseWriter, r *http.Request, project string) {
	if r.Method != http.MethodGet {
		s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	prefix := fmt.Sprintf("projects/%s/subscriptions/", project)
	subs, err := s.listSubscriptionResources(prefix)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	list := make([]map[string]any, 0, len(subs))
	for _, sub := range subs {
		list = append(list, subscriptionJSON(sub))
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"subscriptions": list})
}

func (s *Service) handleSubscription(w http.ResponseWriter, r *http.Request, name, action string) {
	if s.handleSubscriptionAction(w, r, name, action) {
		return
	}
	switch r.Method {
	case http.MethodPut:
		var body subscriptionResource
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			s.writeErr(w, http.StatusBadRequest, "invalid json")
			return
		}
		body.Name = name
		if body.AckDeadlineSeconds == 0 {
			body.AckDeadlineSeconds = 10
		}
		if body.Topic == "" {
			s.writeErr(w, http.StatusBadRequest, "topic required")
			return
		}
		if _, err := s.store.Get(nsTopics, body.Topic); err != nil {
			s.writeErr(w, http.StatusNotFound, "topic not found: "+body.Topic)
			return
		}
		if err := s.putSubscription(body); err != nil {
			s.writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if body.PushConfig != nil && body.PushConfig.PushEndpoint != "" {
			s.startPusher(body)
		}
		s.writeJSON(w, http.StatusOK, body)
	case http.MethodGet:
		data, err := s.store.Get(nsSubscriptions, name)
		if err != nil {
			s.writeErr(w, http.StatusNotFound, "subscription not found")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	case http.MethodDelete:
		if err := s.store.Delete(nsSubscriptions, name); err != nil {
			s.writeErr(w, http.StatusNotFound, "subscription not found")
			return
		}
		s.stopPusher(name)
		s.mu.Lock()
		delete(s.queues, name)
		s.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	default:
		s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleSubscriptionAction dispatches the verb actions (pull,
// acknowledge, modifyAckDeadline). It reports whether action matched
// one of them; a non-POST method on a known action gets 405.
func (s *Service) handleSubscriptionAction(w http.ResponseWriter, r *http.Request, name, action string) bool {
	switch action {
	case "pull":
		if r.Method != http.MethodPost {
			s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
		s.pull(w, r, name)
		return true
	case "acknowledge":
		if r.Method != http.MethodPost {
			s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
		s.acknowledge(w, r, name)
		return true
	case "modifyAckDeadline":
		if r.Method != http.MethodPost {
			s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return true
		}
		s.modifyAckDeadline(w, r, name)
		return true
	}
	return false
}

func (s *Service) putSubscription(sub subscriptionResource) error {
	data, _ := json.Marshal(sub)
	return s.store.Put(nsSubscriptions, sub.Name, data)
}

func (s *Service) pull(w http.ResponseWriter, r *http.Request, subName string) {
	var body pullRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	received, err := s.PullMessages(subName, body.MaxMessages)
	if err != nil {
		s.writeErr(w, http.StatusNotFound, "subscription not found")
		return
	}
	resp := pullResponse{ReceivedMessages: make([]receivedMessage, 0, len(received))}
	for _, m := range received {
		resp.ReceivedMessages = append(resp.ReceivedMessages, receivedMessage{
			AckID: m.AckID,
			Message: pubsubMessage{
				Data:        base64.StdEncoding.EncodeToString(m.Message.Data),
				Attributes:  m.Message.Attributes,
				MessageID:   m.Message.ID,
				PublishTime: m.Message.PublishTime,
				OrderingKey: m.Message.OrderingKey,
			},
		})
	}
	s.writeJSON(w, http.StatusOK, resp)
}

func (s *Service) acknowledge(w http.ResponseWriter, r *http.Request, subName string) {
	var body ackRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := s.Acknowledge(subName, body.AckIDs); err != nil {
		s.writeErr(w, http.StatusNotFound, "subscription not found")
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Service) modifyAckDeadline(w http.ResponseWriter, r *http.Request, subName string) {
	var body struct {
		AckIDs             []string `json:"ackIds"`
		AckDeadlineSeconds int      `json:"ackDeadlineSeconds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := s.ModifyAckDeadline(subName, body.AckIDs, body.AckDeadlineSeconds); err != nil {
		s.writeErr(w, http.StatusNotFound, "subscription not found")
		return
	}
	w.WriteHeader(http.StatusOK)
}

// subAckSeconds looks up the current ack deadline for a subscription. The
// second return is false if the subscription no longer exists, which the
// caller uses as an exit signal.
func (s *Service) subAckSeconds(name string) (int, bool) {
	data, err := s.store.Get(nsSubscriptions, name)
	if err != nil {
		return 0, false
	}
	var sub subscriptionResource
	if err := json.Unmarshal(data, &sub); err != nil {
		return 0, false
	}
	if sub.AckDeadlineSeconds <= 0 {
		return 10, true
	}
	return sub.AckDeadlineSeconds, true
}

// ---- Update / push config / seek / detach (pure-Go) ----

// updateSubscription applies the field mask paths to the stored record.
// The topic path is immutable, and an empty or unknown mask is rejected;
// both match real Pub/Sub error behaviour.
func (s *Service) updateSubscription(name string, mask []string, labels map[string]string, ackDeadline int, push *pushConfig, retention string) (subscriptionResource, error) {
	sub, err := s.getSubscription(name)
	if err != nil {
		return subscriptionResource{}, ErrSubMissing
	}
	if len(mask) == 0 {
		return subscriptionResource{}, ErrInvalidMask
	}
	for _, path := range mask {
		switch path {
		case "labels":
			sub.Labels = labels
		case "ack_deadline_seconds":
			if ackDeadline <= 0 {
				return subscriptionResource{}, ErrInvalidMask
			}
			sub.AckDeadlineSeconds = ackDeadline
		case "push_config":
			sub.PushConfig = push
		case "message_retention_duration":
			sub.MessageRetentionDuration = retention
		case "topic":
			return subscriptionResource{}, ErrInvalidMask
		default:
			return subscriptionResource{}, ErrInvalidMask
		}
	}
	if err := s.putSubscription(sub); err != nil {
		return subscriptionResource{}, err
	}
	return sub, nil
}

// modifyPushConfig replaces or clears the push config. An empty config or a
// config without an endpoint means "pull only": stop the pusher. A config
// with an endpoint replaces it and restarts pushing while the sub exists.
func (s *Service) modifyPushConfig(name string, push *pushConfig) error {
	sub, err := s.getSubscription(name)
	if err != nil {
		return ErrSubMissing
	}
	clear := push == nil || push.PushEndpoint == ""
	if !clear && push.PushEndpoint == "" {
		return ErrInvalidMask
	}
	if clear {
		sub.PushConfig = nil
	} else {
		sub.PushConfig = push
	}
	if err := s.putSubscription(sub); err != nil {
		return err
	}
	s.stopPusher(name)
	if !clear {
		s.startPusher(sub)
	}
	return nil
}

// seek drops every backlog entry covered by the target and exposes the rest
// as unacknowledged. Entries already delivered-and-acked (expunged) never
// come back — the real service has the same guarantee.
func (s *Service) seek(subName string, at time.Time, snapshot string) error {
	sub, err := s.getSubscription(subName)
	if err != nil {
		return ErrSubMissing
	}
	haveTime := !at.IsZero()
	if haveTime == (snapshot != "") {
		// Both or neither: the real service rejects both forms.
		return ErrInvalidMask
	}
	offset := uint64(0)
	if snapshot != "" {
		snap, err := s.getSnapshot(snapshot)
		if err != nil {
			return ErrSnapshotMissing
		}
		if snap.Topic != sub.Topic {
			return ErrInvalidMask
		}
		offset = snap.Offset
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	q := s.queues[subName]
	kept := q[:0]
	for _, m := range q {
		drop := false
		if snapshot != "" {
			drop = m.Seq <= offset
		} else {
			drop = !m.Message.PublishTime.After(at)
		}
		if drop {
			continue
		}
		m.Inflight = false
		m.Deadline = time.Time{}
		kept = append(kept, m)
	}
	s.queues[subName] = kept
	return nil
}

// detachSubscription marks the subscription detached. The record stays so
// it can still be updated or deleted; the retained backlog is dropped and
// pushing stops. A second detach fails because the state did not change.
func (s *Service) detachSubscription(name string) error {
	sub, err := s.getSubscription(name)
	if err != nil {
		return ErrSubMissing
	}
	if sub.Detached {
		return ErrAlreadyDetached
	}
	sub.Detached = true
	if err := s.putSubscription(sub); err != nil {
		return err
	}
	s.stopPusher(name)
	s.mu.Lock()
	delete(s.queues, name)
	s.mu.Unlock()
	return nil
}

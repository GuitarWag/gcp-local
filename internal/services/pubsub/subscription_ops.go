package pubsub

import (
	"slices"
	"sort"
	"time"
)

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
		case fieldLabels:
			sub.Labels = labels
		case "ack_deadline_seconds":
			if ackDeadline <= 0 {
				return subscriptionResource{}, ErrInvalidMask
			}
			sub.AckDeadlineSeconds = ackDeadline
		case "push_config":
			sub.PushConfig = push
		case fieldMessageRetention:
			sub.MessageRetentionDuration = retention
		case fieldTopic:
			return subscriptionResource{}, ErrInvalidMask
		default:
			return subscriptionResource{}, ErrInvalidMask
		}
	}
	if err := s.putSubscription(sub); err != nil {
		return subscriptionResource{}, err
	}
	if slices.Contains(mask, "push_config") {
		s.stopPusher(name)
		if sub.PushConfig != nil && sub.PushConfig.PushEndpoint != "" && !sub.Detached {
			s.startPusher(sub)
		}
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
	clears := push == nil || push.PushEndpoint == ""
	if clears {
		sub.PushConfig = nil
	} else {
		sub.PushConfig = push
	}
	if err := s.putSubscription(sub); err != nil {
		return err
	}
	s.stopPusher(name)
	if !clears && !sub.Detached {
		s.startPusher(sub)
	}
	return nil
}

// seek drops every backlog entry covered by the target and exposes the rest
// as unacknowledged. Acked messages live in history; a time seek restores
// those published after the target (the real service replays them). Entries
// dropped by a seek are gone — a later seek never restores them. Snapshot
// seek ignores history, so only messages the ack left in the queue move.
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
		snap, err := s.loadSnapshot(snapshot)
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
	if snapshot != "" {
		return nil
	}
	// Time seek: replay acked messages published after the target. They
	// rejoin the queue with a clean ack state; the stale ack ID goes so
	// only a fresh pull can deliver them again.
	hist := s.history[subName]
	restored := hist[:0]
	rejoined := 0
	for _, m := range hist {
		if !m.Message.PublishTime.After(at) {
			restored = append(restored, m)
			continue
		}
		m.Inflight = false
		m.Deadline = time.Time{}
		m.AckID = ""
		kept = append(kept, m)
		rejoined++
	}
	s.history[subName] = restored
	if rejoined > 0 {
		// Restores append out of publish order; Seq order keeps delivery
		// order stable for the next pull.
		sort.Slice(kept, func(i, j int) bool { return kept[i].Seq < kept[j].Seq })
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
	delete(s.history, name)
	s.mu.Unlock()
	return nil
}

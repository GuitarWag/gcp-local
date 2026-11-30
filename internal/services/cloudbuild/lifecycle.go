package cloudbuild

import (
	"encoding/json"
	"time"
)

// runLifecycle drives build states on a 100 ms tick until Stop. Timestamps
// live in the stored record, so a restart resumes mid-flight builds with
// no recovery code: the ticker recomputes from createTime and startTime.
func (s *Service) runLifecycle() {
	t := time.NewTicker(tickInterval)
	defer t.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-t.C:
			s.tick()
		}
	}
}

func (s *Service) tick() {
	all, err := s.store.List(nsBuilds, "")
	if err != nil {
		return
	}
	now := time.Now().UTC()
	for key, v := range all {
		var rec map[string]any
		if json.Unmarshal(v, &rec) != nil {
			continue
		}
		switch str(rec["status"]) {
		case statusQueued:
			ct, err := parseTime(rec["createTime"])
			if err != nil {
				continue
			}
			if now.Sub(ct) >= s.queuedDuration() {
				s.transition(key, statusWorking, "startTime")
			}
		case statusWorking:
			st, err := parseTime(rec["startTime"])
			if err != nil {
				continue
			}
			if now.Sub(st) >= s.workingDuration() {
				s.transition(key, statusSuccess, "finishTime")
			}
		}
	}
}

// transition applies a compare-and-set move under the service mutex: it
// re-reads the record and refuses to touch a terminal build, so a
// concurrent cancel always wins and a finished build is never mutated.
func (s *Service) transition(key, to, stampField string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := s.store.Get(nsBuilds, key)
	if err != nil {
		return
	}
	var cur map[string]any
	if json.Unmarshal(data, &cur) != nil {
		return
	}
	switch str(cur["status"]) {
	case statusSuccess, statusCancelled:
		return
	}
	cur["status"] = to
	cur[stampField] = time.Now().UTC().Format(time.RFC3339Nano)
	data, err = json.Marshal(cur)
	if err != nil {
		return
	}
	_ = s.store.Put(nsBuilds, key, data)
}

func (s *Service) queuedDuration() time.Duration {
	return time.Duration(s.cfg.Services.Cloudbuild.QueuedSeconds * float64(time.Second))
}

func (s *Service) workingDuration() time.Duration {
	return time.Duration(s.cfg.Services.Cloudbuild.WorkingSeconds * float64(time.Second))
}

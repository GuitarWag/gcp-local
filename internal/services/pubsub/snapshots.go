package pubsub

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ---- Snapshots ----

// snapshotRecord persists the full snapshot state. snapshotResource tags
// subscription, offset and createdAt as json:"-" so the wire body stays
// narrow; this wrapper keeps them in the store instead.
type snapshotRecord struct {
	snapshotResource
	Subscription string    `json:"subscription"`
	Offset       uint64    `json:"offset"`
	CreatedAt    time.Time `json:"createdAt"`
}

func (s *Service) putSnapshot(rec snapshotRecord) error {
	data, _ := json.Marshal(rec)
	return s.store.Put(nsSnapshots, rec.Name, data)
}

func (s *Service) loadSnapshot(name string) (snapshotRecord, error) {
	data, err := s.store.Get(nsSnapshots, name)
	if err != nil {
		return snapshotRecord{}, ErrSnapshotMissing
	}
	var rec snapshotRecord
	if json.Unmarshal(data, &rec) != nil {
		return snapshotRecord{}, ErrSnapshotMissing
	}
	return rec, nil
}

// CreateSnapshot captures the subscription's current sequence counter as the
// offset. ExpireTime is stored and echoed but never enforced.
func (s *Service) createSnapshot(name, subName string, labels map[string]string) (snapshotResource, error) {
	sub, err := s.getSubscription(subName)
	if err != nil {
		return snapshotResource{}, ErrSubMissing
	}
	if name == "" {
		return snapshotResource{}, ErrInvalidMask
	}
	if _, err := s.loadSnapshot(name); err == nil {
		return snapshotResource{}, ErrAlreadyExists
	}
	s.mu.Lock()
	offset := s.subSeq[subName]
	s.mu.Unlock()
	rec := snapshotRecord{
		snapshotResource: snapshotResource{
			Name:       name,
			Topic:      sub.Topic,
			ExpireTime: time.Now().UTC().Add(time.Hour),
			Labels:     labels,
		},
		Subscription: subName,
		Offset:       offset,
		CreatedAt:    time.Now().UTC(),
	}
	if err := s.putSnapshot(rec); err != nil {
		return snapshotResource{}, err
	}
	return rec.snapshotResource, nil
}

func (s *Service) getSnapshot(name string) (snapshotResource, error) {
	rec, err := s.loadSnapshot(name)
	if err != nil {
		return snapshotResource{}, err
	}
	return rec.snapshotResource, nil
}

func (s *Service) listSnapshots(projectPrefix string) ([]snapshotResource, error) {
	all, err := s.store.List(nsSnapshots, projectPrefix)
	if err != nil {
		return nil, err
	}
	out := make([]snapshotResource, 0, len(all))
	for _, v := range all {
		var rec snapshotRecord
		if json.Unmarshal(v, &rec) != nil {
			continue
		}
		out = append(out, rec.snapshotResource)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// UpdateSnapshot mutates only labels. Any other path, and an empty mask,
// is rejected the same way UpdateSubscription rejects them.
func (s *Service) updateSnapshot(name string, mask []string, labels map[string]string) (snapshotResource, error) {
	rec, err := s.loadSnapshot(name)
	if err != nil {
		return snapshotResource{}, err
	}
	if len(mask) != 1 || mask[0] != fieldLabels {
		return snapshotResource{}, ErrInvalidMask
	}
	rec.Labels = labels
	if err := s.putSnapshot(rec); err != nil {
		return snapshotResource{}, err
	}
	return rec.snapshotResource, nil
}

func (s *Service) DeleteSnapshot(name string) error {
	if err := s.store.Delete(nsSnapshots, name); err != nil {
		return ErrSnapshotMissing
	}
	return nil
}

// snapshotJSON maps the wire fields of a snapshot onto the REST shape.
func snapshotJSON(snap snapshotResource) map[string]any {
	out := map[string]any{
		fieldName:  snap.Name,
		fieldTopic: snap.Topic,
	}
	if !snap.ExpireTime.IsZero() {
		out["expireTime"] = snap.ExpireTime.Format(time.RFC3339Nano)
	}
	if len(snap.Labels) > 0 {
		out[fieldLabels] = snap.Labels
	}
	return out
}

func (s *Service) handleSnapshots(w http.ResponseWriter, r *http.Request, project, name, action string) {
	if action != "" {
		s.writeErr(w, http.StatusNotFound, "unknown action: "+action)
		return
	}
	// REST paths carry the bare snapshot ID; the store keys on the full
	// resource name so REST and gRPC see the same snapshots.
	full := fmt.Sprintf("projects/%s/snapshots/%s", project, name)
	switch r.Method {
	case http.MethodPut:
		s.snapshotCreate(w, r, full, name)
	case http.MethodGet:
		if name == "" {
			s.snapshotList(w, r)
			return
		}
		s.snapshotGet(w, r, full)
	case http.MethodDelete:
		s.snapshotDelete(w, r, full)
	case http.MethodPatch:
		s.snapshotUpdate(w, r, full)
	default:
		s.writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Service) snapshotCreate(w http.ResponseWriter, r *http.Request, full, bare string) {
	var body struct {
		Snapshot struct {
			Name         string            `json:"name"`
			Subscription string            `json:"subscription"`
			Labels       map[string]string `json:"labels"`
		} `json:"snapshot"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if body.Snapshot.Name != "" && body.Snapshot.Name != bare && body.Snapshot.Name != full {
		s.writeErr(w, http.StatusBadRequest, "snapshot name mismatch")
		return
	}
	snap, err := s.createSnapshot(full, body.Snapshot.Subscription, body.Snapshot.Labels)
	if err != nil {
		s.writeSnapshotErr(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, snapshotJSON(snap))
}

func (s *Service) snapshotGet(w http.ResponseWriter, _ *http.Request, name string) {
	snap, err := s.getSnapshot(name)
	if err != nil {
		s.writeSnapshotErr(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, snapshotJSON(snap))
}

func (s *Service) snapshotList(w http.ResponseWriter, r *http.Request) {
	pageSize := 0
	if ps := r.URL.Query().Get("pageSize"); ps != "" {
		if n, err := strconv.Atoi(ps); err == nil && n > 0 {
			pageSize = n
		}
	}
	start := 0
	if pt := r.URL.Query().Get("pageToken"); pt != "" {
		if n, err := strconv.Atoi(pt); err == nil {
			start = n
		}
	}
	snaps, err := s.listSnapshots("")
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	end := len(snaps)
	if pageSize > 0 && start+pageSize < end {
		end = start + pageSize
	}
	page := snaps
	if start > 0 || end < len(snaps) {
		if start > len(snaps) {
			start = len(snaps)
		}
		page = snaps[start:end]
	}
	list := make([]map[string]any, 0, len(page))
	for _, snap := range page {
		list = append(list, snapshotJSON(snap))
	}
	resp := map[string]any{fieldSnapshots: list}
	if end < len(snaps) {
		resp["nextPageToken"] = strconv.Itoa(end)
	}
	s.writeJSON(w, http.StatusOK, resp)
}

func (s *Service) snapshotUpdate(w http.ResponseWriter, r *http.Request, name string) {
	var body struct {
		Snapshot struct {
			Name   string            `json:"name"`
			Labels map[string]string `json:"labels"`
		} `json:"snapshot"`
		UpdateMask string `json:"updateMask"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	mask := []string{}
	if body.UpdateMask != "" {
		mask = strings.Split(body.UpdateMask, ",")
	}
	snap, err := s.updateSnapshot(name, mask, body.Snapshot.Labels)
	if err != nil {
		s.writeSnapshotErr(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, snapshotJSON(snap))
}

func (s *Service) snapshotDelete(w http.ResponseWriter, _ *http.Request, name string) {
	if err := s.DeleteSnapshot(name); err != nil {
		s.writeSnapshotErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// writeSnapshotErr maps pure-Go errors onto GCP-style REST bodies.
func (s *Service) writeSnapshotErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrSnapshotMissing):
		s.writeErr(w, http.StatusNotFound, "snapshot not found")
	case errors.Is(err, ErrSubMissing):
		s.writeErr(w, http.StatusNotFound, "subscription not found")
	case errors.Is(err, ErrAlreadyExists):
		s.writeErr(w, http.StatusConflict, "snapshot already exists")
	case errors.Is(err, ErrInvalidMask):
		s.writeErr(w, http.StatusBadRequest, "invalid field mask")
	default:
		s.writeErr(w, http.StatusInternalServerError, err.Error())
	}
}
